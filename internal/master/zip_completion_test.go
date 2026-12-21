package master

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestZIPClaimRequiresValidationAndSurvivesSnapshot(t *testing.T) {
	const dir = "/0DAY/retry"
	const file = dir + "/a.zip"
	v := NewVirtualFileSystem()
	v.AddFile(dir, VFSFile{IsDir: true})
	v.AddFile(dir+"/file_id.diz", VFSFile{Checksum: 11, Size: 10})
	v.AddFile(file, VFSFile{Size: 100, Checksum: 7, ZipPending: true})
	v.AddFile(dir+"/b.zip", VFSFile{Size: 50})
	v.CacheZipExpectedParts(dir, 2, 11)
	old := v.GetFile(file)
	v.AddFile(file, VFSFile{Size: 100}) // Weak remerge during verification.
	check := func(want int) {
		t.Helper()
		s, ok := v.GetReleaseStatus(dir)
		_, _, _, present, total := v.GetZipRaceStats(dir)
		if !ok || s.Total != 2 || total != 2 || s.Present != want || present != want {
			t.Fatalf("status=%+v stats=%d/%d want %d", s, present, total, want)
		}
	}
	check(1)
	if v.claimZipCompletion(dir, 2, 150) {
		t.Fatal("unverified ZIP accepted")
	}
	v.DeleteFile(file)
	check(1)
	v.AddFile(file, VFSFile{Size: 100, Checksum: 9, ZipPending: true})
	v.finishZipValidation(file, old)
	check(1)
	v.finishZipValidation(file, v.GetFile(file))
	check(2)
	if v.claimZipCompletion(dir, 2, 101) || v.claimZipCompletion(dir, 1, 150) {
		t.Fatal("stale snapshot accepted")
	}
	results := make(chan bool, 32)
	for i := 0; i < cap(results); i++ {
		go func() { results <- v.claimZipCompletion(dir, 2, 150) }()
	}
	wins := 0
	for i := 0; i < cap(results); i++ {
		if <-results {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("got %d COMPLETE claims", wins)
	}
	snapshot := filepath.Join(t.TempDir(), "vfs.gob")
	if err := v.SaveToDisk(snapshot); err != nil {
		t.Fatal(err)
	}
	restored := NewVirtualFileSystem()
	if err := restored.LoadFromDisk(snapshot); err != nil {
		t.Fatal(err)
	}
	restored.AddFile(file, VFSFile{Size: 110, Checksum: 10})
	if restored.claimZipCompletion(dir, 2, 160) {
		t.Fatal("duplicate after reload and size change")
	}
	restored.DeleteFile(dir)
	restored.AddFile(dir, VFSFile{IsDir: true})
	restored.AddFile(dir+"/file_id.diz", VFSFile{Size: 10, Checksum: 11})
	restored.AddFile(file, VFSFile{Size: 150})
	restored.CacheZipExpectedParts(dir, 1, 11)
	if !restored.claimZipCompletion(dir, 1, 150) {
		t.Fatal("new release incorrectly suppressed")
	}
}

func BenchmarkZIPClaim(b *testing.B) {
	for _, count := range []int{3, 9, 100} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			v := NewVirtualFileSystem()
			const dir = "/0DAY/bench"
			v.AddFile(dir, VFSFile{IsDir: true})
			v.AddFile(dir+"/file_id.diz", VFSFile{Size: 10, Checksum: 11})
			for i := 0; i < count; i++ {
				v.AddFile(fmt.Sprintf("%s/%d.zip", dir, i), VFSFile{Size: 100})
			}
			v.CacheZipExpectedParts(dir, count, 11)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				v.dirMeta[dir].ZipCompleteClaimed = false
				if !v.claimZipCompletion(dir, count, int64(count)*100) {
					b.Fatal("not complete")
				}
			}
		})
	}
}
