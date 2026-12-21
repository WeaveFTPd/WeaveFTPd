package pre

import (
	"testing"
	"time"

	"weaveftpd/internal/plugin"
	"weaveftpd/internal/user"
)

func TestOutgoingBW(t *testing.T) {
	var reports []string
	var sizes []int64
	var polls int
	p := &Plugin{svc: &plugin.Services{
		EmitEvent: func(kind, dst, rel, sect string, n int64, speed float64, data map[string]string) {
			reports = append(reports, kind+":"+data["user"]+":"+data["cnt_files"])
			sizes = append(sizes, n)
		},
	}}
	const dst = "/MP3/1221/A"
	w := p.openWindow(dst)
	other := p.openWindow(dst + "2")
	started := time.Now()
	a := plugin.ActiveSession{ID: 1, User: "Alice", TransferStartedAt: started, TransferDirection: "download", TransferPath: dst + "/CD1/a", TransferSlaveName: "local", TransferSlaveIdx: 2}
	b := a
	b.ID = 2
	b.TransferSlaveName = ""
	b.TransferBytes = 25
	unrelated := a
	unrelated.TransferPath = dst + "2/a"
	upload := a
	upload.TransferDirection = "upload"
	p.svc.ListActiveSessions = func() []plugin.ActiveSession { return []plugin.ActiveSession{upload, unrelated, a, b} }
	p.svc.GetLiveTransferStats = func() []plugin.LiveTransferStat {
		polls++
		return []plugin.LiveTransferStat{
			{SlaveName: "other", TransferIndex: 2, Direction: "download", Path: a.TransferPath, Transferred: 999},
			{SlaveName: "local", TransferIndex: 2, Direction: "download", Path: a.TransferPath, Transferred: 75},
		}
	}
	p.outgoing("/other")
	if polls != 0 {
		t.Fatal("unrelated poll")
	}
	for _, s := range p.outgoing(dst) {
		w.record(downloadID{s.ID, s.TransferStartedAt}, s.User, s.TransferBytes, false)
	}
	if polls != 1 || w.sample(500*time.Millisecond) != 200 {
		t.Fatal("bad live rate", polls, w.total)
	}
	e := &plugin.Event{Type: plugin.EventDownload, Path: a.TransferPath, Size: 100, User: &user.User{Name: "Alice"}, Extra: map[string]interface{}{"session_id": a.ID, "transfer_started": started}}
	p.OnEvent(e)
	p.OnEvent(e)
	w.record(downloadID{a.ID, started}, "Alice", 75, false)
	e.Extra["session_id"] = b.ID
	e.Size = 25
	p.OnEvent(e)
	e.Extra["transfer_started"] = started.Add(time.Second)
	e.Size = 50
	e.User = &user.User{Name: "Bob"}
	p.OnEvent(e)
	e.Type = plugin.EventUpload
	p.OnEvent(e)
	if w.sample(time.Second) != 75 || w.total != 175 || other.total != 0 {
		t.Fatal(w.total, other.total)
	}
	w.sample(time.Second)
	if rate(w.total, w.active) != 116 || w.users["Alice"].peakBps != 200 {
		t.Fatal("bad average or peak")
	}
	p.reportBW(dst, "A", "MP3", "G", w, []int64{0, 200, 75}, 500)
	p.reportBW(dst+"2", "A2", "MP3", "G", other, []int64{0, 0}, 500)
	if len(reports) != 4 || reports[0] != "PREBW::" || reports[1] != "PREBWINTERVAL::" || reports[2] != "PREBWUSER:Alice:2" || reports[3] != "PREBWUSER:Bob:1" || sizes[0] != 175 || sizes[2] != 125 {
		t.Fatal(reports, sizes)
	}
}

func TestBWBetweenTicks(t *testing.T) {
	var got int64
	p := &Plugin{bwDuration: 1, bwIntervalMs: 100, svc: &plugin.Services{EmitEvent: func(kind, dst, rel, sect string, n int64, speed float64, data map[string]string) {
		if kind == "PREBW" {
			got = n
		}
	}}}
	w := p.openWindow("/A")
	e := &plugin.Event{Type: plugin.EventDownload, Path: "/A/file", Size: 4321, User: &user.User{Name: "Bob"}}
	p.OnEvent(e)
	p.runBWSampler(w, "/A", "A", "X", "G")
	p.OnEvent(e)
	if got != 4321 || w.total != got || len(p.windows) != 0 {
		t.Fatal(got, w.total)
	}
}
