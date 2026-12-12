package user

import (
	"os"
	"testing"
)

func TestSectionRatioAndChargedPartialBytes(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("etc/users", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("etc/passwd", []byte("tester:x:100:100:0:/:/bin/false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("etc/users/tester", []byte("FLAGS 3\nRATIO 3\nCREDITS 1000\n"), 0600); err != nil {
		t.Fatal(err)
	}
	u, err := LoadUser("tester", nil)
	if err != nil {
		t.Fatal(err)
	}
	ratio := 2
	u.UpdateStatsWithUploadRatio(100, true, true, &ratio)
	if u.Credits != 1200 || u.Ratio != 3 {
		t.Fatalf("ratio override mutated user: %+v", u)
	}
	u.UpdateStatsWithCredits(90, false, true)
	u.UpdateStatsWithCredits(10, false, true)
	if u.Credits != 1100 || u.AllDn.Bytes != 100 {
		t.Fatalf("partial plus REST accounting: credits=%d bytes=%d", u.Credits, u.AllDn.Bytes)
	}
	u.UpdateStatsWithCredits(50, false, false)
	if u.Credits != 1100 || u.AllDn.Bytes != 150 {
		t.Fatal("freeleech accounting")
	}
	saved, err := LoadUser("tester", nil)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Credits != 1100 || saved.Ratio != 3 {
		t.Fatal("persisted credits or ratio")
	}
}
