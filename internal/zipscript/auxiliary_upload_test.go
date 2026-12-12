package zipscript

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAuxiliaryUploadPolicies(t *testing.T) {
	cfg := Config{Enabled: true, SampleCheck: AuxiliaryUploadConfig{Enabled: true}, ProofCheck: AuxiliaryUploadConfig{Enabled: true}}
	for _, tc := range []struct {
		dir, name string
		deny      bool
	}{
		{"/TV/Release/Sample", "sample.mkv", false},
		{"/TV/Release/sAmPlEs", "SAMPLE.MP4", false},
		{"/ARCHiVE/TV-SD/Release/Proof", "proof.JPG", false},
		{"/ARCHiVE/TV-SD/Release/Proofs", "proof.mp4", true},
		{"/TV/Release/Proof", "proof.mkv", true},
		{"/TV/Release/Proof", "proof.PNG", false},
		{"/TV/Release/Proof", "proof.jpeg", false},
		{"/TV/Release/Proof", "proof.gif", false},
		{"/TV/Release/Proof", "proof.webp", false},
		{"/TV/Release/Proof", "proof.bmp", false},
		{"/TV/Release/Sample", "other.rar", true},
		{"/TV/Release/Sample", "other.r00", true},
		{"/TV/Release/Sample", "other.sfv", true},
		{"/TV/Release/Sample", "other.nfo", true},
		{"/TV/Release/Sample", "other.zip", true},
		{"/TV/Release/Sample", "subs.srt", true},
		{"/TV/Release/Sample", "proof.jpg", true},
		{"/TV/Release/Proof", "other.r99", true},
		{"/TV/Release/Proof", "other.sfv", true},
		{"/TV/Release/Proof", "other.nfo", true},
		{"/TV/Release/Proof", "subs.sub", true},
		{"/TV/Release/Proof", "README", true},
		{"/TV/Release/Sample/Subs", "movie.mkv", true},
		{"/TV/Release/Proof/nested", "image.jpg", true},
		{"/TV/Release", "Sample/other.rar", true},
		{"/TV/Release", "Subs/subs.rar", false},
		{"/TV/Release", "release.rar", false},
		{"/TV/Release-Sample", "release.rar", false},
		{"/TV/Release/Sample", "sample.mkv.rar", true},
	} {
		t.Run(tc.dir+"/"+tc.name, func(t *testing.T) {
			err := ValidateAuxiliaryUpload(cfg, tc.dir, tc.name)
			if (err != nil) != tc.deny {
				t.Fatalf("deny=%v, error=%v", tc.deny, err)
			}
		})
	}
}

func TestAuxiliaryUploadConfiguration(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("enabled: true\nsample_check:\n  enabled: true\n  allowed_extensions: ['.MKV', jpg]\n  allow_subdirs: true\nproof_check:\n  enabled: true\n  allowed_extensions: []\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sample.mkv", "image.jpg"} {
		if err := ValidateAuxiliaryUpload(cfg, "/TV/R/Sample/nested", name); err != nil {
			t.Fatal(err)
		}
	}
	if err := ValidateAuxiliaryUpload(cfg, "/TV/R/Sample/nested", "other.rar"); err == nil {
		t.Fatal("nested folder bypass")
	}
	if err := ValidateAuxiliaryUpload(cfg, "/TV/R/Proof", "image.jpg"); err == nil {
		t.Fatal("empty list must reject")
	}
	cfg.SampleCheck.Enabled = false
	if err := ValidateAuxiliaryUpload(cfg, "/TV/R/Sample", "other.rar"); err != nil {
		t.Fatal(err)
	}
	cfg.Enabled = false
	if err := ValidateAuxiliaryUpload(cfg, "/TV/R/Proof", "other.rar"); err != nil {
		t.Fatal(err)
	}
}

func TestAuxiliaryUploadCannotBypassWithSFVOrNoCheck(t *testing.T) {
	cfg := Config{Enabled: true, SampleCheck: AuxiliaryUploadConfig{Enabled: true}, ProofCheck: AuxiliaryUploadConfig{Enabled: true}}
	cfg.Sections.SFV = []string{"/TV/*"}
	cfg.Sections.NoCheck = []string{"/ARCHiVE/*"}
	cfg.AllowedFiles.AllowedTypes = []string{"rar", "sfv", "nfo"}
	cfg.AllowedFiles.IgnoredTypes = []string{"rar"}
	for _, dir := range []string{"/TV/R/Sample", "/ARCHiVE/TV-SD/R/Proof"} {
		err := ValidateUpload(cfg, nil, dir, "other.rar", nil, nil, map[string]uint32{"other.rar": 1})
		if err == nil || !strings.Contains(err.Error(), "not allowed in") {
			t.Fatalf("policy bypass in %s: %v", dir, err)
		}
	}
	// Legacy configurations must keep accepting their existing extras.
	cfg.SampleCheck.Enabled = false
	if err := ValidateUpload(cfg, nil, "/ARCHiVE/TV/R/Sample", "other.rar", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}
