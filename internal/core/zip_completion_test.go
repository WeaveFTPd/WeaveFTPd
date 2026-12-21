package core

import (
	"path"
	"testing"
)

type zipSnapshotBridge struct {
	MasterBridge
	files    []MasterFileEntry
	expected int
	cached   bool
	claimed  bool
	calls    int
}

func (b *zipSnapshotBridge) GetSFVData(string) map[string]uint32       { return nil }
func (b *zipSnapshotBridge) GetRaceWallClockMilliseconds(string) int64 { return 1000 }
func (b *zipSnapshotBridge) ListDir(string) []MasterFileEntry          { return b.files }
func (b *zipSnapshotBridge) SyncStatusMarkersForPath(string, bool)     {}
func (b *zipSnapshotBridge) GetZipExpectedParts(string) (int, bool)    { return b.expected, b.cached }
func (b *zipSnapshotBridge) ReadFile(string) ([]byte, error)           { return []byte("[01/03]"), nil }
func (b *zipSnapshotBridge) GetKnownChecksum(string) (uint32, bool)    { return 0, false }
func (b *zipSnapshotBridge) CacheZipExpectedParts(string, int, uint32) {}
func (b *zipSnapshotBridge) ClaimZipCompletion(string, int, int64) bool {
	if b.claimed {
		return false
	}
	b.claimed = true
	return true
}
func (b *zipSnapshotBridge) GetVFSRaceStats(string) ([]VFSRaceUser, []VFSRaceGroup, int64, int, int) {
	return nil, nil, 0, 0, 0
}
func (b *zipSnapshotBridge) RunOnSlaveCommand(string, string, []string, map[string]string, int, string) (string, error) {
	b.calls++
	return "", nil
}

func TestZIPCompleteHookOnceWithoutStandings(t *testing.T) {
	const dir = "/0DAY/1213/Hook-GRP"
	cfg := &Config{Mode: "master"}
	cfg.Zipscript.Enabled = true
	cfg.Zipscript.Sections.Zip = []string{"/0DAY/*"}
	hook := &cfg.Zipscript.Hooks.OnComplete
	hook.Enabled, hook.RunOn, hook.Command = true, "slave", "test"
	b := &zipSnapshotBridge{expected: 1, cached: true}
	s := &Session{Config: cfg, MasterManager: b}
	in := releaseUploadPipelineInput{UploadDir: dir, FileName: "last.zip", FilePath: path.Join(dir, "last.zip")}
	state := releaseUploadPipelineState{EventData: map[string]string{}, RaceComplete: true, RaceTotalFiles: 1, RaceTotalBytes: 100}
	if !reserveUploadPath(in.FilePath) {
		t.Fatal("reservation")
	}
	defer releaseUploadPath(in.FilePath)
	emitReleaseUploadEventAndRace(s, b, in, state)
	if b.claimed || b.calls != 0 {
		t.Fatal("premature completion")
	}
	completeUploadPath(in.FilePath)
	emitReleaseUploadEventAndRace(s, b, in, state)
	emitReleaseUploadEventAndRace(s, b, in, state)
	if b.calls != 1 {
		t.Fatalf("hook calls: %d", b.calls)
	}
}
func (b *zipSnapshotBridge) GetReleaseStatus(string) (ReleaseStatus, bool) {
	if !b.cached {
		return ReleaseStatus{}, false
	}
	return ReleaseStatus{Kind: "zip", Present: len(b.files), Total: b.expected}, true
}

func TestZIPParallelCompletion(t *testing.T) {
	const dir = "/0DAY/1213/Parallel-GRP"
	cfg := &Config{}
	cfg.Zipscript.Enabled = true
	cfg.Zipscript.Sections.Zip = []string{"/0DAY/*"}
	b := &zipSnapshotBridge{expected: 3, files: []MasterFileEntry{
		{Name: "a.zip", Size: 1}, {Name: "b.zip", Size: 100, XferTime: 15}, {Name: "c.zip", Size: 1},
	}}
	a, c := path.Join(dir, "a.zip"), path.Join(dir, "c.zip")
	for _, file := range []string{a, c} {
		if !reserveUploadPath(file) {
			t.Fatal(file)
		}
		defer releaseUploadPath(file)
	}
	check := func(want string, size int64, done bool) {
		t.Helper()
		for _, b.cached = range []bool{false, true} {
			data := map[string]string{}
			_, _, bytes, _, _, complete := populateUploadRaceData(b, cfg, dir, "b.zip", 100, data)
			if complete != done || bytes != size || data["t_present"] != want {
				t.Fatalf("cached=%v: got complete=%t bytes=%d present=%s; want %t/%d/%s", b.cached, complete, bytes, data["t_present"], done, size, want)
			}
		}
	}
	check("1", 100, false)
	b.files[2].Size = 50
	check("1", 100, false) // Full size visible but integrity check still running.
	completeUploadPath(c)
	check("2", 150, false)
	releaseUploadPath(a)
	b.files = b.files[1:]
	check("2", 150, false)
	if !reserveUploadPath(a) {
		t.Fatal("retry blocked")
	}
	b.files = append(b.files, MasterFileEntry{Name: "a.zip", Size: 100})
	check("2", 150, false)
	completeUploadPath(a)
	check("3", 250, true)
}

func TestZIPRejectedLastPartUnblocksComplete(t *testing.T) {
	const dir = "/0DAY/1214/Rejected-GRP"
	cfg := &Config{Mode: "master"}
	cfg.Zipscript.Enabled = true
	cfg.Zipscript.Sections.Zip = []string{"/0DAY/*"}
	hook := &cfg.Zipscript.Hooks.OnComplete
	hook.Enabled, hook.RunOn, hook.Command = true, "slave", "test"
	b := &zipSnapshotBridge{expected: 1, cached: true, files: []MasterFileEntry{{Name: "good.zip", Size: 100, XferTime: 15}}}
	s := &Session{Config: cfg, MasterManager: b}
	foreign := path.Join(dir, "foreign.zip")
	if !reserveUploadPath(foreign) {
		t.Fatal("reservation")
	}
	defer releaseUploadPath(foreign)
	recheckZipAfterRejection(s, b, dir)
	if b.claimed {
		t.Fatal("premature claim")
	}
	releaseUploadPath(foreign)
	recheckZipAfterRejection(s, b, dir)
	recheckZipAfterRejection(s, b, dir)
	if b.calls != 1 {
		t.Fatalf("hooks=%d", b.calls)
	}
}
