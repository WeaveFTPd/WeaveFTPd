package admincommander

import (
	"strings"
	"testing"
)

func TestStaffGroupCommands(t *testing.T) {
	p := New()
	if err := p.Initialize(map[string]interface{}{"admin_commander": map[string]interface{}{
		"gadduser_groups": []string{"iND", "SiteOP"},
	}}); err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]bool{
		"GADDUSER user pass iND *@test": true,
		"GADDUSER user pass SiteOP":     false,
		"GADDUSER user pass Admin":      false,
		"GADDUSER user pass Other":      false,
		"ADDAFFIL Team-1":               true,
		"ADDAFFIL ../Admin":             false,
		"ADDAFFIL sITEop":               false,
		"ADDAFFIL Team /":               false,
	} {
		if (p.checkGroupCommand(strings.Fields(cmd)) == nil) != want {
			t.Fatal(cmd)
		}
	}
}
