package master

import (
	"testing"
	"time"
)

func TestFreshSFVRaceDoesNotWaitForSlaveStats(t *testing.T) {
	sm := NewSlaveManager("127.0.0.1", 1099, false, "", "", 60)
	b := &Bridge{sm: sm}
	sm.vfs.AddFile("/TV/test", VFSFile{IsDir: true})
	sm.vfs.SetSFVData("/TV/test", "release.sfv", map[string]uint32{"a.rar": 1})
	b.liveTransferStatsMu.Lock()
	done := make(chan struct{})
	go func() { b.GetVFSRaceStats("/TV/test"); b.GetVFSRaceStatsFresh("/TV/test"); close(done) }()
	select {
	case <-done:
		b.liveTransferStatsMu.Unlock()
	case <-time.After(time.Second):
		b.liveTransferStatsMu.Unlock()
		<-done
		t.Fatal("SFV race waited on slave-stat mutex")
	}
}

func TestSFVCRCZeroCompletionAndMissing(t *testing.T) {
	v := NewVirtualFileSystem()
	dir := "/TV/test"
	v.AddFile(dir, VFSFile{IsDir: true})
	v.SetSFVData(dir, "release.sfv", map[string]uint32{"a.rar": 1, "b.rar": 0})
	v.AddFile(dir+"/a.rar", VFSFile{Checksum: 1, Size: 100})
	v.AddFile(dir+"/b.rar", VFSFile{Size: 100})
	if v.crcRaceSnapshot(dir) != nil {
		t.Fatal("CRC zero bypassed live checks")
	}
	// Warm the unfiltered cache; a live exclusion must still take precedence.
	v.GetRaceStats(dir)
	for _, active := range []bool{true, false, true} {
		excluded := map[string]bool{"a.rar": true, "b.rar": active}
		_, _, _, present, total := v.GetRaceStatsFiltered(dir, excluded)
		want := 2
		if active {
			want = 1
		}
		if present != want || total != 2 {
			t.Fatalf("active=%v: %d/%d", active, present, total)
		}
		files := v.GetVerifiedSFVPresentFilesFiltered(dir, excluded)
		if len(files) != want {
			t.Fatalf("missing marker disagrees: %v", files)
		}
	}
}

func TestCRCVerifiedSnapshotInvalidation(t *testing.T) {
	v := NewVirtualFileSystem()
	dir := "/TV/test"
	v.AddFile(dir, VFSFile{IsDir: true})
	v.SetSFVData(dir, "release.sfv", map[string]uint32{"a.rar": 1})
	for _, crc := range []uint32{0, 2, 1, 2, 1} {
		v.AddFile(dir+"/a.rar", VFSFile{Checksum: crc, Size: 100})
		cache := v.crcRaceSnapshot(dir)
		want := 0
		if crc == 1 {
			want = 1
		}
		if cache == nil || cache.Present != want || cache.Total != 1 {
			t.Fatalf("CRC %d: %+v", crc, cache)
		}
		files := v.GetVerifiedSFVPresentFilesFiltered(dir, map[string]bool{"a.rar": true})
		if len(files) != want {
			t.Fatalf("CRC %d markers: %v", crc, files)
		}
	}
}

func TestZipStillExcludesActivePayloads(t *testing.T) {
	v := NewVirtualFileSystem()
	dir := "/0DAY/test"
	v.AddFile(dir, VFSFile{IsDir: true})
	v.AddFile(dir+"/a.zip", VFSFile{Size: 100})
	v.AddFile(dir+"/file_id.diz", VFSFile{Checksum: 123})
	v.CacheZipExpectedParts(dir, 1, 123)
	if v.crcRaceSnapshot(dir) != nil {
		t.Fatal("ZIP used CRC fast path")
	}
	v.GetZipRaceStats(dir)
	for _, active := range []bool{true, false, true} {
		_, _, _, present, total := v.GetZipRaceStatsFiltered(dir, map[string]bool{"a.zip": active})
		want := 1
		if active {
			want = 0
		}
		if present != want || total != 1 {
			t.Fatalf("active=%v: %d/%d", active, present, total)
		}
	}
}

func TestSubtreeSnapshotExcludesOtherReleases(t *testing.T) {
	v := NewVirtualFileSystem()
	v.AddFile("/TV/A", VFSFile{IsDir: true})
	v.AddFile("/TV/A/Sample/sample.mkv", VFSFile{Size: 100})
	v.AddFile("/TV/AB/other.rar", VFSFile{Size: 200})
	files := v.SubtreeFiles("/TV/A")
	if files["/TV/A/Sample/sample.mkv"] == nil || files["/TV/AB/other.rar"] != nil {
		t.Fatalf("%v", files)
	}
	files["/TV/A/Sample/sample.mkv"].Size = 999
	if v.GetFile("/TV/A/Sample/sample.mkv").Size != 100 {
		t.Fatal("snapshot mutated VFS")
	}
}
