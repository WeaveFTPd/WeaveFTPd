package imdb

import (
	"errors"
	"testing"
	"time"
	"weaveftpd/internal/plugin"
)

type jobTestBridge struct{ plugin.MasterBridge }

func (jobTestBridge) WriteFile(string, []byte) error { return errors.New("write failed") }

func TestMetadataQueueFullAllowsReadmission(t *testing.T) {
	h := New()
	h.sections = []string{"MOVIE"}
	h.svc = &plugin.Services{Bridge: jobTestBridge{}}
	evt := &plugin.Event{Type: plugin.EventMKDir, Path: "/MOVIE/The.Matrix.1999.1080p.BluRay-GRP", Filename: "The.Matrix.1999.1080p.BluRay-GRP", Section: "MOVIE"}
	for i := 0; i < cap(h.jobs); i++ {
		h.jobs <- job{}
	}
	h.OnEvent(evt)
	if h.pending[evt.Path] || h.seen[evt.Path] {
		t.Fatal("rejected job retained")
	}
	<-h.jobs
	h.OnEvent(evt)
	if !h.pending[evt.Path] || h.seen[evt.Path] {
		t.Fatal("job not readmitted")
	}
	before := len(h.jobs)
	h.OnEvent(evt)
	if len(h.jobs) != before {
		t.Fatal("duplicate queued")
	}
}

func TestMetadataJobRetryAndDedupe(t *testing.T) {
	h := New()
	j := job{dirPath: "/TEST/Release"}
	h.pending[j.dirPath] = true
	calls := 0
	h.runJobWith(j, func(job) bool { calls++; return calls == 2 }, 0)
	if calls != 2 || !h.seen[j.dirPath] || h.pending[j.dirPath] {
		t.Fatalf("calls=%d seen=%v pending=%v", calls, h.seen, h.pending)
	}
}

func TestMetadataFailedJobReleased(t *testing.T) {
	h := New()
	j := job{dirPath: "/TEST/Release"}
	h.pending[j.dirPath] = true
	calls := 0
	h.runJobWith(j, func(job) bool { calls++; return false }, 0)
	if calls != 3 || h.seen[j.dirPath] || h.pending[j.dirPath] {
		t.Fatalf("calls=%d seen=%v pending=%v", calls, h.seen, h.pending)
	}
}

func TestMetadataStopCancelsRetry(t *testing.T) {
	h := New()
	j := job{dirPath: "/TEST/Release"}
	h.pending[j.dirPath] = true
	start := time.Now()
	h.runJobWith(j, func(job) bool { h.Stop(); return false }, time.Hour)
	if time.Since(start) > time.Second || h.pending[j.dirPath] || h.seen[j.dirPath] {
		t.Fatal("stop did not cancel retry and release pending state")
	}
}

func TestMetadataEvictionPreservesPending(t *testing.T) {
	h := New()
	for i := 0; i < 2000; i++ {
		h.seen[time.Unix(int64(i), 0).String()] = true
	}
	h.pending["queued"] = true
	h.finishJob("success", true)
	if len(h.seen) != 2000 || !h.pending["queued"] || !h.seen["success"] {
		t.Fatal("completed eviction affected pending jobs")
	}
	h.finishJob("queued", false)
	if h.pending["queued"] || h.seen["queued"] {
		t.Fatal("failed admission was retained")
	}
}
