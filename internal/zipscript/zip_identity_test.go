package zipscript

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestZipDIZIdentity(t *testing.T) {
	const ref = "Office Recovery v5.4\r\n[DATE:2026/12/14] [DiSK:03/08]"
	for _, tt := range []struct {
		a, b    string
		foreign bool
	}{
		{ref, "office recovery V5.4\n[DATE:2026/12/14] [disk:08/08]", false},
		{ref, "Partition Recovery v5.6 [DATE:2026/12/14] [DiSK:01/21]", true},
		{ref, "Office Recovery Portable v5.4 [DATE:2026/12/14] [DiSK:01/08]", true},
		{"RazorSQL [01/23]", "RazorSQL [09/21]", true},
		{"Game [01/08]", "Other [02/08]", true},
		{"Game [01/08]", "Game [02/08]", false},
		{"Game ( 1 / 12 )", "Game ( 2 / 12 )", false},
		{ref, "", false},
	} {
		if got := ForeignZipDIZ([]byte(tt.a), []byte(tt.b)); got != tt.foreign {
			t.Errorf("%q vs %q: foreign=%t", tt.a, tt.b, got)
		}
	}
	if ParseZipExpectedPartsFromDIZ([]byte("Trojan [NEXT-ZXS]")) != 0 {
		t.Fatal("unmarked ZIP inferred complete")
	}
}

type testDIZStore struct {
	ref    []byte
	writes int
}

type foreignZipBridge struct {
	ZipRuntimeBridge
	deleted []string
}

func (b *foreignZipBridge) CheckZipIntegrity(string) (bool, error) { return false, ErrForeignZIP }
func (b *foreignZipBridge) DeleteFile(name string) error {
	b.deleted = append(b.deleted, name)
	return nil
}

func TestZipDIZRejectOnlyUploadedPart(t *testing.T) {
	cfg := Config{Enabled: true, Sections: SectionsConfig{Zip: []string{"/0DAY/*/*"}}}
	const dir = "/0DAY/1214/Office"
	const file = dir + "/foreign.zip"
	b := &foreignZipBridge{}
	bad, err := CheckUploadedZipIntegrity(b, cfg, dir, file, "foreign.zip")
	if !bad || !errors.Is(err, ErrForeignZIP) || len(b.deleted) != 1 || b.deleted[0] != file {
		t.Fatalf("bad=%t err=%v deleted=%v", bad, err, b.deleted)
	}
	for _, name := range []string{"good.rar", "good.sfv", "good.lha", "good.dms"} {
		if bad, err := CheckUploadedZipIntegrity(b, cfg, dir, dir+"/"+name, name); bad || err != nil || len(b.deleted) != 1 {
			t.Fatal(name, bad, err)
		}
	}
}

func (s *testDIZStore) GetFileSize(string) int64 {
	if s.ref == nil {
		return -1
	}
	return int64(len(s.ref))
}
func (s *testDIZStore) ReadFile(string) ([]byte, error)    { return s.ref, nil }
func (s *testDIZStore) WriteFile(_ string, b []byte) error { s.ref = b; s.writes++; return nil }

func TestZipDIZConcurrentFirstPart(t *testing.T) {
	store := &testDIZStore{}
	results := make(chan error, 32)
	for i := 0; i < 32; i++ {
		go func(title string) { results <- CheckReleaseDIZ(store, "/0DAY/1214/R", []byte(title+" [01/08]")) }([]string{"First", "Second"}[i%2])
	}
	rejected := 0
	for i := 0; i < 32; i++ {
		if err := <-results; errors.Is(err, ErrForeignZIP) {
			rejected++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if rejected != 16 || store.writes != 1 {
		t.Fatalf("rejected=%d writes=%d", rejected, store.writes)
	}
}

func TestZipDIZLocalRejectOnlyForeign(t *testing.T) {
	cfg := Config{Enabled: true, Sections: SectionsConfig{Zip: []string{"/0DAY/*/*"}}}
	dir := t.TempDir()
	for _, tt := range []struct {
		name, diz string
		reject    bool
	}{
		{"a.zip", "Office [01/02]", false}, {"b.zip", "Office [02/02]", false}, {"other.zip", "Other [01/02]", true},
	} {
		p := filepath.Join(dir, tt.name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		entry, err := w.Create("FILE_ID.DIZ")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(tt.diz)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		bad, err := LocalCheckUploadedZipIntegrity(cfg, "/0DAY/1214/R", p, tt.name)
		if bad != tt.reject || (tt.reject && !errors.Is(err, ErrForeignZIP)) || (!tt.reject && err != nil) {
			t.Fatalf("%s: %v %v", tt.name, bad, err)
		}
		if _, err := os.Stat(p); os.IsNotExist(err) != tt.reject {
			t.Fatal(tt.name, err)
		}
	}
	if ref, err := os.ReadFile(filepath.Join(dir, "file_id.diz")); err != nil || string(ref) != "Office [01/02]" {
		t.Fatal(string(ref), err)
	}
}
