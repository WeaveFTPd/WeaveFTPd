package pre

import (
	"path"
	"strings"
	"time"

	"weaveftpd/internal/plugin"
)

type downloadID struct {
	session uint64
	start   time.Time
}

type bwUser struct {
	bytes, pending, peakBps int64
	files                   int
	active                  time.Duration
}

type bwWindow struct {
	start  time.Time
	users  map[string]*bwUser
	seen   map[downloadID]int64
	total  int64
	active time.Duration
}

func (p *Plugin) openWindow(dst string) *bwWindow {
	p.bwMu.Lock()
	defer p.bwMu.Unlock()
	if p.windows == nil {
		p.windows = make(map[string]*bwWindow)
	}
	w := &bwWindow{start: time.Now(), users: make(map[string]*bwUser), seen: make(map[downloadID]int64)}
	p.windows[dst] = w
	return w
}

func (p *Plugin) Stop() error {
	p.bwMu.Lock()
	p.windows = nil
	p.bwMu.Unlock()
	return nil
}

func (p *Plugin) OnEvent(e *plugin.Event) error {
	if e == nil || e.Type != plugin.EventDownload || e.User == nil || e.Size <= 0 {
		return nil
	}
	p.bwMu.Lock()
	defer p.bwMu.Unlock()
	for dst, w := range p.windows {
		if strings.HasPrefix(e.Path, dst+"/") {
			id, _ := e.Extra["session_id"].(uint64)
			started, _ := e.Extra["transfer_started"].(time.Time)
			w.record(downloadID{id, started}, e.User.Name, e.Size, true)
		}
	}
	return nil
}

// The final DOWNLOAD may arrive before a pending slave poll returns.
// A negative watermark closes the transfer, including for stale polls.
func (w *bwWindow) record(id downloadID, name string, n int64, done bool) {
	if n <= 0 || name == "" {
		return
	}
	delta := n
	if !id.start.IsZero() {
		if id.start.Before(w.start) {
			return
		}
		prev := w.seen[id]
		if prev < 0 {
			return
		}
		delta = max(n-prev, 0)
		if done {
			w.seen[id] = -1
		} else {
			w.seen[id] = max(prev, n)
		}
	} else if !done {
		return
	}
	u := w.users[name]
	if u == nil {
		u = &bwUser{}
		w.users[name] = u
	}
	u.pending += delta
	u.bytes += delta
	w.total += delta
	if done {
		u.files++
	}
}

func rate(n int64, elapsed time.Duration) int64 {
	if elapsed <= 0 {
		return 0
	}
	return int64(float64(n) / elapsed.Seconds())
}

// Average over intervals carrying traffic, not the idle tail after the PRE.
func (w *bwWindow) sample(elapsed time.Duration) int64 {
	var total int64
	for _, u := range w.users {
		if u.pending == 0 {
			continue
		}
		u.active += elapsed
		u.peakBps = max(u.peakBps, rate(u.pending, elapsed))
		total += u.pending
		u.pending = 0
	}
	if total > 0 {
		w.active += elapsed
	}
	return rate(total, elapsed)
}

func (p *Plugin) outgoing(dst string) []plugin.ActiveSession {
	if p.svc == nil || p.svc.ListActiveSessions == nil {
		return nil
	}
	var result []plugin.ActiveSession
	var live []plugin.LiveTransferStat
	fetched := false
	for _, s := range p.svc.ListActiveSessions() {
		if s.TransferDirection != "download" || !strings.HasPrefix(s.TransferPath, dst+"/") {
			continue
		}
		if s.TransferSlaveName != "" && p.svc.GetLiveTransferStats != nil {
			if !fetched {
				live = p.svc.GetLiveTransferStats()
				fetched = true
			}
			for _, x := range live {
				if x.SlaveName == s.TransferSlaveName && x.TransferIndex == s.TransferSlaveIdx && x.Direction == "download" && path.Clean(x.Path) == s.TransferPath {
					s.TransferBytes = max(s.TransferBytes, x.Transferred)
					break
				}
			}
		}
		result = append(result, s)
	}
	return result
}

func (p *Plugin) runBWSampler(w *bwWindow, dst, relname, section, group string) {
	duration, interval := p.bwDuration, p.bwIntervalMs
	if duration <= 0 {
		duration = 30
	}
	if interval <= 0 {
		interval = 500
	}
	poll := min(time.Duration(interval)*time.Millisecond, time.Duration(duration)*time.Second)
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	last := w.start
	end := last.Add(time.Duration(duration) * time.Second)
	samples := []int64{0}
	for range ticker.C {
		sessions := p.outgoing(dst)
		p.bwMu.Lock()
		if p.windows[dst] != w {
			p.bwMu.Unlock()
			return
		}
		for _, s := range sessions {
			w.record(downloadID{s.ID, s.TransferStartedAt}, s.User, s.TransferBytes, false)
		}
		now := time.Now()
		samples = append(samples, w.sample(now.Sub(last)))
		last = now
		done := !now.Before(end)
		if done {
			delete(p.windows, dst)
		}
		p.bwMu.Unlock()
		if done {
			break
		}
	}
	p.reportBW(dst, relname, section, group, w, samples, interval)
}
