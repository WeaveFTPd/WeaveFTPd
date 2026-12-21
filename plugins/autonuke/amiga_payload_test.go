package autonuke

import (
	"os"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"weaveftpd/internal/plugin"
)

func TestFixReleaseExclusions(t *testing.T) {
	cfg := loadConfig(map[string]interface{}{})
	cfg.NukedPrefix = "[NUKED]-"
	cfg.AffilsDirs = nil
	cfg.Excludes = []string{"PRE", "dirfix", "nfofix", "samplefix", ".fix.", "_fix_"}
	h := &Handler{cfg: cfg}
	for name, skip := range map[string]bool{
		"H.A.T_Honor_among_Thieves_Preview_AMIGA-FIX_LTD": false,
		"Show-NFOFIX": false, "Show.PRE-GRP": true, "Show.SAMPLEFIX-GRP": true,
		"Show.DiRFiX-GRP": true, "Show.PROOF.SUBS.NFOFiX.German-GRP": true, "Show.FIX-GRP": true,
	} {
		if h.skipRelease(releaseCandidate{Name: name, Path: "/TV/" + name}) != skip {
			t.Errorf("unexpected exclusion for %s", name)
		}
	}
}

func TestAmigaArchivesAreNotHalfEmptyWithDefaultPolicy(t *testing.T) {
	data, err := os.ReadFile("config.yml.dist")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"release.dms", "release.LHA", "release.zip", "release.nfo"} {
		t.Run(name, func(t *testing.T) {
			cfg := loadConfig(raw)
			cfg.StateDir = t.TempDir()
			dir := "/0DAY/1115/Release-bADkARMA"
			bridge := &testBridge{entries: map[string][]plugin.FileEntry{dir: {{Name: name, Size: 100}}}}
			h := &Handler{cfg: cfg, svc: &plugin.Services{Bridge: bridge}}
			rel := releaseCandidate{Path: dir, Name: "Release-bADkARMA", ModTime: time.Now().Add(-90 * time.Minute).Unix()}
			got := h.handleHalfEmpty(rel)
			if want := name == "release.nfo"; got != want {
				t.Fatalf("half-empty=%v, want %v", got, want)
			}
		})
	}
}
