package announce

import (
	"path/filepath"
	"strings"
	"testing"

	"weaveftpd/sitebot/internal/event"
	tmpl "weaveftpd/sitebot/internal/template"
)

func TestArchiveMessages(t *testing.T) {
	for _, name := range []string{"pzsng", "drftpd", "fallback"} {
		p := New()
		if name != "fallback" {
			th, err := tmpl.LoadTheme(filepath.Join("..", "..", "etc", "templates", name+".theme"))
			if err != nil {
				t.Fatal(err)
			}
			p.theme = th
		}
		for _, tc := range []struct{ kind, label, area, action string }{
			{"SPACEARCHIVE", "ARCHIVE-TV", "ARCHIVE", "ARCHIVING"},
			{"SPACEOFFSITE", "OFFSITE-TV", "OFFSITE ARCHIVE", "ARCHIVING"},
			{"SPACEDELETE", "OFFSITE-TV", "OFFSITE ARCHIVE", "DELETING"},
			{"SPACEDELETE", "ARCHIVE-TV", "ARCHIVE", "DELETING"},
		} {
			out, err := p.OnEvent(&event.Event{Type: event.EventCustom, Section: "ARCHIVE", Path: "/vault/MP3/1218/Releasename", Data: map[string]string{
				"announce_type": tc.kind, "orig_section": "MP3", "date_folder": "1218", "relname": "Releasename", "size_mb": "638.4", "ftp_date": "18-12-2026 06:41:26", "destination_label": tc.label, "target_path": "/DISK10/MP3", "message": "DISK10",
			}})
			if err != nil || len(out) != 1 || out[0].Type != tc.kind {
				t.Fatal(out, err)
			}
			msg := out[0].Text
			for _, part := range []string{"[SPACEKEEPER]", tc.action, "[MP3/1218]", "Releasename", "638.4 MB", "18-12-2026 06:41:26", tc.area} {
				if !strings.Contains(msg, part) || strings.Contains(msg, "DISK") || strings.Contains(msg, "OFFSITE") != strings.Contains(tc.area, "OFFSITE") {
					t.Fatal(name, part, msg)
				}
			}
			if name != "fallback" {
				if strings.Count(msg, "\x02") != 2 || !strings.HasPrefix(msg, "\x02\x0310[SPACEKEEPER]\x03\x02 ") {
					t.Fatalf("only the Spacekeeper prefix should be bold: %q", msg)
				}
				for _, part := range []string{"\x0310[SPACEKEEPER]", "\x030718-12", "\x0312" + tc.area, "\x0314Releasename", "\x03" + p.sectionColor("MP3", 2) + "[MP3/1218]"} {
					if !strings.Contains(msg, part) {
						t.Fatalf("%s missing %q in %q", name, part, msg)
					}
				}
			}
		}
	}
}
