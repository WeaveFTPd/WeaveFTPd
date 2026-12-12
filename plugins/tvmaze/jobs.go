package tvmaze

import "time"

func (h *Handler) finishJob(p string, success bool) {
	h.seenMu.Lock()
	defer h.seenMu.Unlock()
	delete(h.pending, p)
	if !success {
		return
	}
	if h.seen == nil {
		h.seen = make(map[string]bool)
	}
	// Evict completed entries only; queued/running jobs remain deduplicated.
	if len(h.seen) >= 2000 {
		for old := range h.seen {
			delete(h.seen, old)
			break
		}
	}
	h.seen[p] = true
}

func (h *Handler) runJob(j job) {
	h.runJobWith(j, h.doLookup, 2*time.Second)
}

func (h *Handler) runJobWith(j job, lookup func(job) bool, delay time.Duration) {
	success := false
	defer func() { h.finishJob(j.dirPath, success) }()
	for attempt := 0; attempt < 3; attempt++ {
		select {
		case <-h.stopCh:
			return
		default:
		}
		if lookup(j) {
			success = true
			return
		}
		if attempt == 2 {
			return
		}
		timer := time.NewTimer(delay << attempt)
		select {
		case <-h.stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
