package master

import "testing"

func TestArchiveSFVPresence(t *testing.T) {
	const dir = "/vault/Test"
	for _, tc := range []struct {
		name string
		size int64
		crc  uint32
		want int
	}{
		{"unknown", 30, 0, 2}, {"verified", 30, 22, 2},
		{"wrong", 30, 23, 1}, {"empty", 0, 0, 1}, {"absent", 30, 0, 1},
		{"marker", 30, 0, 1}, {"pending", 30, 0, 1}, {"link", 30, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := NewVirtualFileSystem()
			v.AddFile(dir, VFSFile{IsDir: true})
			v.AddFile(dir+"/release.sfv", VFSFile{Size: 100})
			v.AddFile(dir+"/first.r00", VFSFile{Size: 20, Checksum: 11})
			if tc.name != "absent" {
				v.AddFile(dir+"/last.rar", VFSFile{Size: tc.size, Checksum: tc.crc, IsSymlink: tc.name == "link"})
			}
			if tc.name == "marker" {
				v.AddFile(dir+"/last.rar-MISSING", VFSFile{})
			}
			v.SetSFVData(dir, "release.sfv", map[string]uint32{"first.r00": 11, "LAST.RAR": 22})
			s, ok := v.releaseStatus(dir, func(p string) bool { return tc.name == "pending" && p == dir+"/last.rar" })
			if !ok || s.Total != 2 || s.Present != tc.want || len(s.MissingFiles) != 2-tc.want || s.TotalBytes != int64(20+30*(tc.want-1)) {
				t.Fatalf("status: %+v", s)
			}
			if tc.name == "unknown" {
				_, _, _, present, total := v.GetRaceStatsFiltered(dir, nil)
				if present != 1 || total != 2 {
					t.Fatalf("race changed to %d/%d", present, total)
				}
			}
		})
	}
}
