package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"weaveftpd/internal/acl"
	"weaveftpd/internal/user"
	"weaveftpd/internal/zipscript"
)

type archiveWireBridge struct {
	statSpaceTestBridge
	present int
}

func (b *archiveWireBridge) GetVFSRaceStats(dir string) ([]VFSRaceUser, []VFSRaceGroup, int64, int, int) {
	return nil, nil, int64(b.present) << 20, b.present, 98
}

func TestArchiveCompleteSTAT(t *testing.T) {
	const dir = "/ARCHiVE/BLURAY-UHD/Yi.Yi.2000.COMPLETE.UHD.BLURAY-DEATH"
	raceDir := strings.TrimPrefix(dir, "/ARCHiVE")
	root := t.TempDir()
	for _, p := range []string{raceDir, dir} {
		if err := os.MkdirAll(filepath.Join(root, p), 0755); err != nil {
			t.Fatal(err)
		}
	}
	b := &archiveWireBridge{}
	b.root = root
	s := &Session{CurrentDir: "/", Config: &Config{Mode: "master", StoragePath: root, ACLBasePath: "/", SiteNameShort: "HV"},
		User: &user.User{Name: "test"}, MasterManager: b, ACLEngine: &acl.Engine{RulesByType: map[string][]acl.Rule{
			"list": {{Type: "list", Path: "/*", Requirement: &acl.Requirement{Anyone: true}}},
		}}}
	z := &s.Config.Zipscript
	on := true
	z.Enabled = true
	z.List.StatusBarEnabled = &on
	z.List.StatusBarDirectory = &on
	z.List.MissingFiles = &on
	z.List.StatusPaths = []zipscript.StatusPath{{Archive: "/ARCHiVE", Source: "/"}}
	z.Sections.SFV = []string{"/BLURAY-UHD/*"}
	if !zipscript.ShowMissingFilesForDir(*z, zipscript.StatusRulePath(*z, dir)) {
		t.Fatal("archive should use the RACE missing-file rule")
	}
	for _, present := range []int{98, 97, 98} {
		b.present = present
		race := statSpaceWireCommand(t, s, "STAT -l "+raceDir)
		reply := statSpaceWireCommand(t, s, "STAT -l "+dir)
		_, raceStatus, raceOK := strings.Cut(race, "[HV]")
		_, archiveStatus, archiveOK := strings.Cut(reply, "[HV]")
		if !raceOK || !archiveOK || raceStatus != archiveStatus {
			t.Fatalf("RACE %q differs from archive %q", race, reply)
		}
		want := 0
		if present == 98 {
			want = 1
		}
		if !strings.Contains(reply, "drwxr-xr-x") || strings.Count(reply, " - COMPLETE ) - [HV]") != want {
			t.Fatalf("present=%d: %s", present, reply)
		}
	}
}

type archiveStatusBridge struct {
	zipSnapshotBridge
	got string
}

func (b *archiveStatusBridge) GetVFSRaceStats(dir string) ([]VFSRaceUser, []VFSRaceGroup, int64, int, int) {
	b.got = dir
	if strings.HasSuffix(dir, "/House-GRP") {
		return nil, nil, 65 << 20, 2, 2
	}
	return nil, nil, 100, 98, 98
}

func (b *archiveStatusBridge) GetDirMediaInfo(dir string) map[string]string {
	if dir == b.got {
		return map[string]string{"genre": "House", "year": "2026"}
	}
	return nil
}

func TestArchiveMusicBanner(t *testing.T) {
	cfg := &Config{}
	z := &cfg.Zipscript
	z.Enabled, z.Audio.Enabled = true, true
	z.Sections.SFV = []string{"/MP3/*/*", "/FLAC/*/*"}
	z.List.StatusPaths = []zipscript.StatusPath{
		{Archive: "/ARCHiVE", Source: "/"},
		{Archive: "/backup/music", Source: "/FLAC"},
	}
	const want = "[HV] - ( 65M 2F - COMPLETE - House 2026 ) - [HV]"
	for _, dir := range []string{"/MP3/1217/House-GRP", "/ARCHiVE/MP3/1217/House-GRP", "/backup/music/1217/House-GRP"} {
		if got := dirRaceStatusName(&archiveStatusBridge{}, cfg, dir, "HV"); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
}

func TestArchiveStatusListing(t *testing.T) {
	cfg := &Config{}
	z := &cfg.Zipscript
	on := true
	z.Enabled = true
	z.List.StatusBarEnabled = &on
	z.List.StatusBarDirectory = &on
	z.Sections.SFV = []string{"/BLURAY-UHD/*", "/FOREIGN/TV-FR/*", "/FLAC/*/*", "/in/video/*"}
	if zipscript.ShowStatusBarForDir(*z, "/ARCHiVE/BLURAY-UHD/Yi.Yi") {
		t.Fatal("unconfigured archive path must not be special")
	}
	z.List.StatusPaths = []zipscript.StatusPath{
		{Archive: "/ARCHiVE", Source: "/"},
		{Archive: "/ARCHiVE", Source: "/FOREIGN"},
		{Archive: "/storage/2026/movies/", Source: "/in/video"},
	}
	z.Sections.Zip = []string{"/0DAY/*/*"}
	z.Sections.NoCheck = []string{"/ARCHiVE/FLAC/1211/*"}
	for _, dir := range []string{"/ARCHiVE/BLURAY-UHD/Yi.Yi", "/ARCHiVE/TV-FR/Show", "/ARCHIVE/FLAC/0517/Album", "/storage/2026/movies/Film"} {
		b := &archiveStatusBridge{}
		_, p, n := dirRaceProgress(b, cfg, dir)
		if !zipscript.StatusBarDirectoryForDir(*z, dir) || p != 98 || n != 98 || b.got != dir || zipscript.UsesRaceEntry(*z, dir) {
			t.Fatalf("unexpected archive status for %s: %d/%d from %q", dir, p, n, b.got)
		}
	}
	for _, dir := range []string{"/ARCHiVE/FLAC/1211/Album", "/ARCHiVE/BLURAY-UHD/Yi.Yi/Sample", "/ARCHiVE/FLAC/0517"} {
		if zipscript.ShowStatusBarForDir(*z, dir) {
			t.Fatalf("unexpected status for %s", dir)
		}
	}
	b := &zipSnapshotBridge{expected: 2, cached: true, files: []MasterFileEntry{{Name: "a.zip", Size: 10}}}
	_, p, n := dirRaceProgress(b, cfg, "/ARCHiVE/0DAY/1213/Game")
	if p != 1 || n != 2 {
		t.Fatalf("incomplete zip: %d/%d", p, n)
	}
}

func TestArchiveNukePath(t *testing.T) {
	db, err := newNukeHistoryDB(filepath.Join(t.TempDir(), "nukes.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.db.Close()
	const from = "/FLAC/0517"
	const to = "/ARCHiVE/FLAC/0517"
	for _, parent := range []string{from, from + "0", "/MP3/0517"} {
		if err := db.RecordNuke(NukeHistoryEntry{CurrentPath: parent + "/[NUKED]-X", OriginalPath: parent + "/X", Reason: "bad CRC", Status: "active", ReleaseName: "X"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.MoveActivePath(from, to); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{to, from + "0", "/MP3/0517"} {
		e, err := db.FindActiveByPath(parent + "/[NUKED]-X")
		if err != nil || e == nil || e.Reason != "bad CRC" || (parent == to && e.OriginalPath != from+"/X") {
			t.Fatalf("%s: %+v %v", parent, e, err)
		}
	}
}
