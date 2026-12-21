package zipscript

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"path"
	"regexp"
	"strings"
	"sync"
)

var ErrForeignZIP = errors.New("file_id.diz does not match this release")

// Only serialize establishing the reference DIZ, never decompression.
var dizLocks [256]sync.Mutex

func lockZipDIZ(dir string) func() {
	m := &dizLocks[byte(crc32.ChecksumIEEE([]byte(path.Clean(dir))))]
	m.Lock()
	return m.Unlock
}

var (
	dizCounter = regexp.MustCompile(`(?i)\b(?:disk|disc|part|file|volume|vol)\s*[:#.-]?\s*[0-9ox*]+\s*(?:/|of)\s*[0-9ox]+`)
	dizWords   = regexp.MustCompile(`[a-z0-9]+`)
)

func dizIdentity(data []byte) string {
	s := dizCounter.ReplaceAllString(strings.ToLower(string(data)), " ")
	s = zipDIZTotalRE.ReplaceAllString(s, " ")
	return strings.Join(dizWords.FindAllString(s, -1), " ")
}

// Compare the release, not the per-volume disk number. A missing DIZ
// alone is not evidence that an otherwise valid legacy part is foreign.
func ForeignZipDIZ(reference, incoming []byte) bool {
	if len(reference) == 0 || len(incoming) == 0 || bytes.Equal(reference, incoming) {
		return false
	}
	a, b := ParseZipExpectedPartsFromDIZ(reference), ParseZipExpectedPartsFromDIZ(incoming)
	if a > 0 && b > 0 && a != b {
		return true
	}
	x, y := dizIdentity(reference), dizIdentity(incoming)
	return x != "" && y != "" && x != y
}

// InspectZip collects bounded metadata during the existing CRC pass.
func InspectZip(filename string) ([]byte, error) {
	z, err := zip.OpenReader(filename)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var diz []byte
	files := 0
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		files++
		name := strings.ToLower(path.Clean(strings.ReplaceAll(f.Name, "\\", "/")))
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		var data []byte
		const limit = 64 << 10
		if name == "file_id.diz" && f.UncompressedSize64 <= limit {
			data, err = io.ReadAll(io.LimitReader(rc, limit+1))
			if len(data) > limit {
				err = fmt.Errorf("metadata exceeds declared size")
			}
		} else {
			_, err = io.Copy(io.Discard, rc)
		}
		closeErr := rc.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if name == "file_id.diz" {
			if len(diz) > 0 && !bytes.Equal(diz, data) {
				return nil, fmt.Errorf("conflicting file_id.diz entries")
			}
			diz = data
		}
	}
	if files == 0 {
		return nil, fmt.Errorf("zip file empty")
	}
	return diz, nil
}
