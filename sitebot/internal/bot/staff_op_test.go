package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"weaveftpd/sitebot/internal/event"
	"weaveftpd/sitebot/internal/irc"
)

func TestStaffAutoOp(t *testing.T) {
	dir := t.TempDir()
	cfg := &StaffACLConfig{UsersDir: dir, Permissions: filepath.Join(dir, "permissions.yml"), Channel: "#staff", AutoOpUsers: []string{"tester"}}
	if err := os.WriteFile(cfg.Permissions, []byte("roles:\n  staff:\n    any_groups: [Admin]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tester"), []byte("FLAGS 3\nGROUP Admin 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	conn := &recordingConn{}
	b := &Bot{Config: &Config{StaffACL: cfg}, IRC: &irc.Bot{Conn: conn, Connected: true}}
	e := &event.Event{User: "tester", Data: map[string]string{"inviter": "tester"}}
	b.staffInvite(cfg, e, "tester", []string{"#chat"})
	b.observeStaff(":tester!u@host JOIN :#chat")
	if len(conn.writes) != 0 {
		t.Fatal("premature op")
	}
	b.observeStaff(":tester!u@host PRIVMSG #staff :!help")
	b.observeStaff(":tester!u@host PRIVMSG #staff :!help")
	b.observeStaff(":tester!u@host JOIN :#private")
	b.observeStaff(":tester!u@host QUIT :bye")
	b.observeStaff(":tester!u@host JOIN :#staff")
	if len(conn.writes) != 2 || strings.TrimSpace(conn.writes[0]) != "MODE #chat +o tester" || strings.TrimSpace(conn.writes[1]) != "MODE #staff +o tester" {
		t.Fatal(conn.writes)
	}
}
