package core

import (
	"strings"
	"testing"
	"weaveftpd/internal/zipscript"
)

type archivePresenceBridge struct {
	MasterBridge
	present int
}

func (b archivePresenceBridge) ArchiveSFVStatus(string) (ReleaseStatus, bool) {
	return ReleaseStatus{Kind: "sfv", TotalBytes: 65 << 20, Present: b.present, Total: 2}, true
}
func (b archivePresenceBridge) GetVFSRaceStats(string) ([]VFSRaceUser, []VFSRaceGroup, int64, int, int) {
	return nil, nil, 0, 0, 2
}
func TestArchiveSFVBanner(t *testing.T) {
	cfg := &Config{}
	z := &cfg.Zipscript
	z.Enabled = true
	z.Sections.SFV = []string{"/games/*"}
	z.List.StatusPaths = []zipscript.StatusPath{{Archive: "/vault", Source: "/"}}
	b := archivePresenceBridge{present: 2}
	if got := dirRaceStatusName(b, cfg, "/vault/games/Test", "FTP"); !strings.Contains(got, "65M 2F - COMPLETE") {
		t.Fatal(got)
	}
	if got := dirRaceStatusName(b, cfg, "/games/Test", "FTP"); !strings.Contains(got, " 0% COMPLETE") {
		t.Fatal(got)
	}
	b.present = 1
	if got := dirRaceStatusName(b, cfg, "/vault/games/Test", "FTP"); !strings.Contains(got, "50% COMPLETE") {
		t.Fatal(got)
	}
}
