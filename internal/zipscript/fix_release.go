package zipscript

import (
	"path"
	"strings"
)

// ReleaseTags excludes the trailing scene group, which may itself contain tags.
func ReleaseTags(name string) []string {
	name = path.Base(name)
	if i := strings.LastIndexByte(name, '-'); i > 0 {
		name = name[:i]
	}
	return strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == ' '
	})
}

func IsFixRelease(name string) bool {
	tags := ReleaseTags(name)
	for i, tag := range tags {
		if i == 0 {
			continue // A release needs a title before its metadata.
		}
		tag = strings.TrimRight(tag, "0123456789")
		if isSpecificFixTag(tag) {
			return true
		}
		if tag != "FIX" {
			continue
		}
		// Accept split tags like NFO.FIX anywhere, but a bare FIX only
		// at the end, not in a title such as The.Fix.S01E01.
		if i > 1 && isSpecificFixTag(tags[i-1]+"FIX") {
			return true
		}
		if i == len(tags)-1 && tags[i-1] != "THE" {
			return true
		}
	}
	return false
}

func isSpecificFixTag(tag string) bool {
	switch tag {
	case "DIRFIX", "NFOFIX", "SAMPLEFIX", "PROOFFIX", "SUBFIX", "SUBSFIX",
		"SFVFIX", "RARFIX", "ZIPFIX", "CRACKFIX", "AUDIOFIX", "VIDEOFIX", "SYNCFIX", "CUEFIX",
		"TRACKFIX", "ID3FIX", "DIZFIX", "PROOFIX", "MENUFIX", "SYNCHFIX", "SIZEFIX",
		"M3UFIX", "PPFFIX", "TAGFIX", "COVERFIX", "SOUNDFIX", "AC3FIX", "INFOFIX",
		"TRACKSFIX", "AVIFIX", "REGIONFIX", "DIRNFOFIX", "NFODIRFIX", "NFOCUEFIX",
		"CUENFOFIX", "ID3V2FIX", "FILEFIX", "ISOFIX", "IFOFIX", "PARFIX", "YEARFIX",
		"NAMEFIX", "SUBPACKFIX", "PACKFIX", "FILENAMEFIX", "LABELFIX", "LANGUAGEFIX",
		"VOBFIX", "CHAPTERFIX", "FRAMEFIX", "FILESIZEFIX", "SUBSYNCFIX", "TITLEFIX",
		"TRACKLISTFIX", "TRACKNAMEFIX", "DIRIFIX", "DRIFIX", "DIFIX", "DIIRFIX",
		"DIRNAMEFIX", "MENUEFIX":
		return true
	}
	return false
}
