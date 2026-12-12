package template

import (
	"strings"
	"testing"
)

func TestInfoLabelsBoldCyan(t *testing.T) {
	theme, err := LoadTheme("../../etc/templates/pzsng.theme")
	if err != nil {
		t.Fatal(err)
	}
	for key, label := range map[string]string{"AUDIOINFO": "AUDIO-INFO", "MEDIAINFO": "SAMPLE-INFO", "TVINFO": "TV-INFO", "MOVIEINFO": "MOVIE-INFO"} {
		raw, ok := theme.Announces[key]
		if !ok {
			t.Fatalf("missing %s", key)
		}
		lines := strings.Split(Render(raw, map[string]string{"relname": "Release", "section_colored": "\x0302TV\x03"}), "\n")
		wantLines := 1
		if key == "TVINFO" || key == "MOVIEINFO" {
			wantLines = 3
		}
		if len(lines) != wantLines {
			t.Fatalf("%s: expected %d lines, got %d", key, wantLines, len(lines))
		}
		for i, line := range lines {
			if !strings.HasPrefix(line, "\x02\x0310"+label+":\x03\x02 ") {
				t.Errorf("%s prefix or formatting reset: %q", key, line)
			}
			if i == 0 && !strings.Contains(line, "\x0302TV\x03") {
				t.Errorf("section color lost: %q", line)
			}
			if i > 0 && strings.Contains(line, "Release") {
				t.Errorf("release repeated on detail line: %q", line)
			}
		}
	}
}

func TestMovieInfoLongReleaseKeepsCastTogether(t *testing.T) {
	theme, err := LoadTheme("../../etc/templates/pzsng.theme")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{
		"relname":         "American.Pie.2.Tu.Segunda.Vez.Es.Mejor.2001.UNRATED.LATiN.SPANiSH.BDRip.x264-CEBRAY",
		"section_colored": "\x0302X264-SD-FOREIGN\x03", "title": "American Pie 2",
		"year": "2001", "genre": "Comedy", "rating": "6.5", "votes": "290816",
		"metacritic": "43", "runtime": "108min", "language": "English",
		"link": "https://www.imdb.com/title/tt0252866/", "director": "J.B. Rogers",
		"stars": "Shannon Elizabeth, Jason Biggs, Alyson Hannigan", "sec_c4": "02", "sec_c5": "03",
	}
	lines := strings.Split(Render(theme.Announces["MOVIEINFO"], vars), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], vars["stars"]) {
		t.Fatalf("cast must stay together on the third line: %q", lines)
	}
	for _, line := range lines {
		if len(line) > 350 {
			t.Errorf("line exceeds conservative IRC payload budget: %d bytes: %q", len(line), line)
		}
	}
}
