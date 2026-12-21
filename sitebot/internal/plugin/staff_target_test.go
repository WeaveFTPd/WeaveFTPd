package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStaffTarget(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"default.user": "FLAGS 3\nGROUP NoGroup 0",
		"normal": "GROUP iND 0\nFLAGS 3",
		"operator": "PRIMARY_GROUP Admin\nGROUP SiteOP 0",
		"primary": "PRIMARY_GROUP siteop",
		"flag": "FLAGS 31",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"operator", "primary", "flag", "../normal", "default.user", "missing"} {
		if CheckStaffTarget(dir, name, false) == nil {
			t.Fatal(name)
		}
	}
	if CheckStaffTarget(dir, "normal", false) != nil || CheckStaffTarget(dir, "new", true) != nil || CheckStaffTarget(dir, "Operator", true) == nil {
		t.Fatal("account creation or lookup")
	}
}
