package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestXDupeFileChecks(t *testing.T) {
	const dir = "/xd-check"
	if !reserveUploadPath(dir + "/active.rar") {
		t.Fatal("already reserved")
	}
	defer releaseUploadPath(dir + "/active.rar")
	bridge := &xdupeBenchBridge{files: []MasterFileEntry{
		{Name: "zero.rar"}, {Name: "active.rar", Size: 1}, {Name: "pending.rar", Size: 1, UploadPending: true},
		{Name: "Done.RAR", Size: 5}, {Name: "done.rar", Size: 5}, {Name: "Other.zip", Size: 1}, {Name: "File.nfo", Size: 1}, {Name: "dir.rar", IsDir: true},
	}}
	for mode, want := range [][]string{
		{"active.rar", "Done.RAR", "Other.zip", "pending.rar", "zero.rar"},
		{"active.rar", "Done.RAR", "Other.zip", "pending.rar"},
		{"Done.RAR", "Other.zip"},
	} {
		conn := &bufferConn{}
		s := &Session{Conn: conn, Config: &Config{XdupeEnabled: true, XdupeFileCheck: mode, XdupePatterns: []string{"*.r??", "*.ZIP"}}, XDupeMode: 3}
		names := s.masterXDupeNames(bridge, dir)
		for _, name := range []string{"zero.rar", "active.rar", "File.nfo"} {
			conn.Reset()
			writeUploadAlreadyInProgressResponse(s, name, names)
			lines := strings.Split(strings.TrimSuffix(conn.String(), "\r\n"), "\r\n")
			if len(lines) != len(want)+1 || !strings.HasPrefix(lines[len(lines)-1], "553 ") {
				t.Fatalf("mode %d: %q", mode, lines)
			}
			for i, w := range want {
				if lines[i] != "553-X-DUPE: "+w {
					t.Fatalf("mode %d: %q", mode, lines)
				}
			}
		}
	}
}

func TestXDupeDisabledSkipsListing(t *testing.T) {
	bridge := &xdupeBenchBridge{}
	for _, s := range []*Session{{Config: &Config{XdupeEnabled: true}}, {Config: &Config{}, XDupeMode: 3}} {
		if len(s.masterXDupeNames(bridge, "/")) != 0 || bridge.lists != 0 {
			t.Fatal("unexpected listing")
		}
	}
}

func TestXDupeLocalStrict(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"empty.zip": "", "full.ZIP": "data", "other.nfo": "data"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	conn := &bufferConn{}
	s := &Session{Conn: conn, Config: &Config{XdupeEnabled: true, XdupePatterns: []string{"*.zip"}, XdupeFileCheck: 2}, XDupeMode: 3}
	if got := s.localXDupeNames(dir, "/"); !slices.Equal(got, []string{"full.ZIP"}) {
		t.Fatal(got)
	}
	writeDuplicateFileResponse(s, "empty.zip", nil)
	if conn.String() != "553 File exists.\r\n" {
		t.Fatal(conn.String())
	}
}

func TestXDupeInvalidConfig(t *testing.T) {
	c := Config{XdupeFileCheck: 3, XdupePatterns: []string{"[bad"}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "xdupe_file_check") || !strings.Contains(err.Error(), "xdupe_patterns") {
		t.Fatal(err)
	}
}
