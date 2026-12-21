package core

import (
	"testing"

	"gopkg.in/yaml.v3"
	"weaveftpd/internal/zipscript"
)

func TestArchiveViews(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
plugins:
  spacekeeper:
    dry_run: true
    rules:
      - {action: archive_oldest, paths: ["/music/*/*"], destination: /store/albums, destination_dated: true, show_status: true}
      - {action: archive_oldest, paths: ["/foreign/shows/*"], destination: /store/tv, show_status: true}
    archive_views:
      - {source: /music, destination: /other}
`), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := loadArchiveViews(&cfg); err != nil {
		t.Fatal(err)
	}
	z := cfg.Zipscript
	z.Enabled = true
	z.Sections.SFV = []string{"/music/*/*", "/foreign/shows/*"}
	on := true
	z.Race.CWDRaceStats = &on
	for dir, want := range map[string]string{
		"/store/albums/1218/Album": "/music/1218/Album",
		"/store/tv/Series": "/foreign/shows/Series",
		"/other/1218/Album": "/music/1218/Album",
	} {
		if zipscript.StatusRulePath(z, dir) != want || !zipscript.RaceStatsOnCWDForDir(z, dir) || zipscript.UsesRaceEntry(z, dir) {
			t.Errorf("wrong archive rules for %s", dir)
		}
	}
	cfg.Plugins["spacekeeper"]["archive_views"] = []interface{}{map[string]interface{}{"destination": "relative", "source": "/"}}
	if loadArchiveViews(&cfg) == nil {
		t.Fatal("accepted relative archive prefix")
	}
}
