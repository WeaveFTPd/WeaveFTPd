package bot

import (
	"os"
	"path/filepath"
	"testing"

	"weaveftpd/sitebot/internal/event"
)

func TestStaffInviteACL(t *testing.T) {
	dir := t.TempDir()
	c := StaffACLConfig{UsersDir: dir, Permissions: filepath.Join(dir, "permissions.yml"), Channel: "#staff"}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("permissions.yml", "roles:\n  staff:\n    any_of:\n      - any_groups: [Admin, SiteOP]\n      - all_flags: ['1']\n")
	write("tester", "FLAGS 3\nPRIMARY_GROUP Admin\nGROUP Admin 0\n")
	write("regular", "FLAGS 3\nGROUP L33CH 0\n")
	write("disabled", "FLAGS 16\nGROUP SiteOP 0\n")
	if !c.allowed("tester") || c.allowed("regular") || c.allowed("disabled") || c.allowed("missing") || c.allowed("") {
		t.Fatal("incorrect staff ACL")
	}
	b := &Bot{}
	c.InviteChannels = []string{"#staff-spam", "#STAFF-SPAM", "#staff"}
	write("operator", "FLAGS 1\nGROUP SiteOP 0\n")
	for _, account := range []string{"tester", "operator"} {
		invite := &event.Event{User: account, Data: map[string]string{"inviter": account}}
		channels := []string{"#chat"}
		if account == "operator" {
			channels = append(channels, "#staff", "#STAFF-SPAM")
		}
		got := b.staffInvite(&c, invite, account, channels)
		if len(got) != 3 || got[0] != "#chat" || got[1] != "#staff" || got[2] != "#staff-spam" {
			t.Fatalf("%s: %v", account, got)
		}
	}
	evt := &event.Event{User: "regular", Data: map[string]string{"inviter": "regular"}}
	targets := b.staffInvite(&c, evt, "other", []string{"#chat", "#staff", "#staff-spam"})
	if len(targets) != 1 || targets[0] != "#chat" {
		t.Fatal("non-staff invite")
	}
	write("tester", "FLAGS 3\nGROUP iND 0\n")
	if c.allowed("tester") {
		t.Fatal("retained staff after group removal")
	}
}

func TestInviteSession(t *testing.T) {
	var s staffSessions
	for _, end := range []string{"QUIT :bye", "PART #staff", "NICK :new", "CHGHOST a b", "KICK #staff abc"} {
		s.begin("tester", "ABC", "#staff")
		s.observe(":abc!u@host JOIN :#staff")
		if s.lookup("abc", "u@host") != "tester" || s.lookup("abc", "other@host") != "" {
			t.Fatal("wrong session")
		}
		s.observe(":abc!u@host " + end)
		s.observe(":abc!u@host JOIN :#staff")
		if s.lookup("abc", "u@host") != "" {
			t.Fatal(end)
		}
	}
	s.begin("tester", "abc", "#staff")
	s.observe(":server 302 Bot :abc=+u@hidden")
	s.observe(":abc!u@host PRIVMSG #chat :!site help")
	if s.lookup("abc", "u@host") != "" || s.lookup("abc", "u@hidden") != "" {
		t.Fatal("bound a non-staff message")
	}
	s.observe(":abc!u@host PRIVMSG #staff :!site help")
	if s.lookup("abc", "u@host") != "tester" {
		t.Fatal("existing channel member")
	}
}
