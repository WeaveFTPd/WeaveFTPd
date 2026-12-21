package zipscript

import (
	"strings"
	"testing"
)

func TestAdditionalFixTags(t *testing.T) {
	for _, tag := range strings.Fields(`
		TRACKFIX ID3FIX DIZFIX PROOFIX MENUFIX SYNCHFIX SIZEFIX M3UFIX PPFFIX TAGFIX COVERFIX
		SOUNDFIX AC3FIX INFOFIX TRACKSFIX AVIFIX REGIONFIX DIRNFOFIX NFODIRFIX NFOCUEFIX
		CUENFOFIX ID3V2FIX FILEFIX ISOFIX IFOFIX PARFIX YEARFIX NAMEFIX SUBPACKFIX PACKFIX
		FILENAMEFIX LABELFIX LANGUAGEFIX VOBFIX CHAPTERFIX FRAMEFIX FILESIZEFIX SUBSYNCFIX
		TITLEFIX TRACKLISTFIX TRACKNAMEFIX DIRIFIX DRIFIX DIFIX DIIRFIX DIRNAMEFIX MENUEFIX
		DIRFIX2 NFOFIX2 TRACKFIX2`) {
		if !IsFixRelease("Title."+strings.ToLower(tag)+".German-GRP") || IsFixRelease("Title.2026-"+tag) {
			t.Errorf("incorrect metadata/group distinction for %s", tag)
		}
	}
}

func TestFixReleaseMarkers(t *testing.T) {
	cfg := Config{Enabled: true, Sections: SectionsConfig{SFV: []string{"/TV/*"}, ReleaseCheck: []string{"/TV/*"}},
		Incomplete: IncompleteConfig{Enabled: true, NoSFVIndicator: "[no-sfv]-%0", NFOIndicator: "[no-nfo]-%0"}}
	for name, fix := range map[string]bool{
		"Spider.Man.Brand.New.Day.2026.iNTERNAL.PROOF.SUBS.NFOFiX.German.DL.1080p.BluRay.x264-DETAiLS": true,
		"Show.S01E02.DIRFIX-GRP": true, "Show.SAMPLEFIX-GRP": true,
		"Show_FIX-GRP": true, "Show.SAMPLE.FIX-GRP": true, "Show.SUBFiX2-GRP": true,
		"Show.NFO.FIX.German-GRP": true, "Show.TRACKFIX2-GRP": true,
		"The.Fix.S01E01.WEB-GRP": false, "The_Fix-GRP": false, "Artist-The_Fix-WEB-GRP": false,
		"Mattafix-Album-WEB-GRP": false, "Airfix.Product-GRP": false,
		"Game.HOTFIX2-GRP": false, "Game.FIXED-GRP": false, "Show.UNKNOWNFIX-GRP": false,
		"H.A.T_Honor_among_Thieves_Preview_AMIGA-FIX_LTD": false,
		"Normal.Show-NFOFIX":                              false, "Show.PREFIX-GRP": false, "Fixer.Upper.S01-GRP": false,
	} {
		rel := StatusMarkerRelease{Name: name, Path: "/TV/" + name, HasNFO: true, FileCount: 1}
		got := BuildStatusMarkerEntries(cfg, "/TV", []StatusMarkerRelease{rel})
		if IsFixRelease(name) != fix || (len(got) == 0) != fix {
			t.Errorf("%s: fix=%v, markers=%v", name, fix, got)
		}
	}
}
