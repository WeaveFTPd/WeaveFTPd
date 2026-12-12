package core

import "testing"

func TestSectionCreditPolicy(t *testing.T) {
	ratio := 3
	c := &Config{CreditRules: []CreditRule{{Path: "/FREE", Freeleech: true}, {Path: "/FREE/PAID", UploadRatio: &ratio}}}
	s := &Session{Config: c}
	if !s.downloadIsFree("/FREE/a.rar") || s.downloadIsFree("/FREE-OTHER/a.rar") || s.downloadIsFree("/FREE/PAID/a.rar") {
		t.Fatal("section boundary or precedence")
	}
	if got := c.creditRule("/FREE/PAID/a.rar"); got.UploadRatio == nil || *got.UploadRatio != 3 {
		t.Fatal("ratio missing")
	}
	if c.creditRule("/TV/a.rar").UploadRatio != nil {
		t.Fatal("default user ratio changed")
	}
}
