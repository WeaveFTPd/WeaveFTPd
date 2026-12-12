package autonuke

import (
	"errors"
	"path"
	"strings"
	"testing"
	"time"

	"weaveftpd/internal/plugin"
)

func TestHalfEmptyMainPayloadOnly(t *testing.T) {
	for _, tc := range []struct {
		file string
		half bool
	}{
		{"Sample/video.mkv", true}, {"sAmPlE/video.mkv", true},
		{"CD1/Sample/video.mkv", true}, {"Subs/subs.rar", true},
		{"Proof/proof.mkv", true}, {"Covers/cover.zip", true},
		{"video.mkv", false}, {"CD1/video.rar", false},
		{"DISC2/video.r00", false}, {"release.zip", false},
		{"release.dms", false}, {"release.LHA", false},
		{"Samples.Of.Life/video.mkv", false},
	} {
		t.Run(tc.file, func(t *testing.T) {
			root := "/TV/Release-GRP"
			b := &testBridge{entries: map[string][]plugin.FileEntry{root: {{Name: "release.nfo"}}}}
			parent := root
			parts := strings.Split(tc.file, "/")
			for _, part := range parts[:len(parts)-1] {
				b.entries[parent] = append(b.entries[parent], plugin.FileEntry{Name: part, IsDir: true})
				parent = path.Join(parent, part)
			}
			b.entries[parent] = append(b.entries[parent], plugin.FileEntry{Name: parts[len(parts)-1]})
			cfg := config{StateDir: t.TempDir(), HalfEmpty: timedPayloadRule{
				timedRule:         timedRule{Enabled: true, WarnEnabled: true, WarnAfterMin: 60, NukeAfterMin: 240, Multiplier: 10, Reason: "Half-Empty"},
				PayloadExtensions: []string{"mkv", "rar", "r00", "zip", "dms", "lha"},
			}}
			var commands []string
			h := &Handler{cfg: cfg, svc: &plugin.Services{Bridge: b}, siteRunner: func(args string) ([]string, error) { commands = append(commands, args); return []string{"200 OK"}, nil }}
			rel := releaseCandidate{Path: root, Name: "Release-GRP", ModTime: time.Now().Add(-90 * time.Minute).Unix()}
			if got := h.handleHalfEmpty(rel); got != tc.half {
				t.Fatalf("half empty=%v want %v", got, tc.half)
			}
			if len(commands) != 0 {
				t.Fatal("nuked before configured deadline")
			}
			rel.ModTime = time.Now().Add(-5 * time.Hour).Unix()
			h.handleHalfEmpty(rel)
			if (len(commands) == 1) != tc.half {
				t.Fatalf("wrong nuke decision: %v", commands)
			}
		})
	}
}

func TestCleanupOnlySections(t *testing.T) {
	old := time.Now().Add(-4 * time.Hour).Unix()
	recent := time.Now().Add(-time.Minute).Unix()
	b := &testBridge{entries: map[string][]plugin.FileEntry{
		"/TV":               {{Name: "Normal", IsDir: true}},
		"/ARCHiVE/TV":       {{Name: "[NUKED]-Old", IsDir: true, ModTime: old}, {Name: "Normal", IsDir: true, ModTime: old}, {Name: "[NUKED]-Young", IsDir: true, ModTime: recent}, {Name: "[NUKED]-Link", IsDir: true, IsSymlink: true, ModTime: old}},
		"/ARCHiVE/MP3":      {{Name: "1120", IsDir: true}, {Name: "1121", IsDir: true, IsSymlink: true}},
		"/ARCHiVE/MP3/1120": {{Name: "[NUKED]-Music", IsDir: true, ModTime: old}},
		"/ARCHiVE/MP3/1121": {{Name: "[NUKED]-NotHere", IsDir: true, ModTime: old}},
	}}
	var commands []string
	h := &Handler{cfg: config{StateDir: t.TempDir(), Sections: []string{"/TV/*"}, NukedPrefix: "[NUKED]-", DeleteNukes: deleteRule{DeleteAfterMin: 180, Sections: []string{"/ARCHiVE/TV/*", "/ARCHiVE/TV/*", "/ARCHiVE/MP3/*/*"}}}, svc: &plugin.Services{Bridge: b}, siteRunner: func(args string) ([]string, error) { commands = append(commands, args); return []string{"200 OK"}, nil }}
	if got := h.listReleaseCandidates(); len(got) != 1 || got[0].Path != "/TV/Normal" {
		t.Fatalf("cleanup sections leaked into nuke scan: %+v", got)
	}
	h.cleanupOldNukes()
	if len(commands) != 2 || len(b.deleted) != 2 {
		t.Fatalf("unexpected cleanup: %v / %v", commands, b.deleted)
	}
	for _, cmd := range commands {
		if cmd != "WIPE /ARCHiVE/TV/[NUKED]-Old" && cmd != "WIPE /ARCHiVE/MP3/1120/[NUKED]-Music" {
			t.Fatal(cmd)
		}
	}
	commands = nil
	b.deleted = nil
	h.siteRunner = func(args string) ([]string, error) { return nil, errors.New("slave unavailable") }
	h.cleanupOldNukes()
	if len(b.deleted) != 0 {
		t.Fatal("removed VFS after failed WIPE")
	}
}

func TestLoadCleanupSections(t *testing.T) {
	c := loadConfig(map[string]interface{}{"sections": []interface{}{"/TV"}, "delete_nukes": map[string]interface{}{"sections": []interface{}{"/ARCHiVE/MP3/*/*", "/ARCHiVE/TV"}}})
	if len(c.DeleteNukes.Sections) != 2 || c.DeleteNukes.Sections[1] != "/ARCHiVE/TV/*" || len(c.Sections) != 1 {
		t.Fatalf("wrong config: %+v", c.DeleteNukes)
	}
}
