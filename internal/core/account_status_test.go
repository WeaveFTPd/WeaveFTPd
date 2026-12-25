package core

import (
	"os"
	"strings"
	"testing"

	"weaveftpd/internal/user"
)

func TestAccountStatusCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("etc/users", 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"normal": "FLAGS 63\nGROUP iND 0\nUPLOADSLOTS 6\n",
		"op":     "FLAGS 1\n", "group": "FLAGS 3\nGROUP SiteOP 0\n",
	} {
		if err := os.WriteFile("etc/users/"+name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	actor := &user.User{Flags: "3"}
	run := func(cmd, name, code string) {
		conn := &protocolTestConn{}
		s := &Session{Conn: conn, User: actor, Config: &Config{}}
		s.DispatchSiteCommand([]string{cmd, name})
		if !strings.HasPrefix(conn.out.String(), code) {
			t.Fatal(cmd, name, conn.out.String())
		}
	}
	run("ENABLE", "normal", "550")
	actor.PrimaryGroup = "Admin"
	run("DISABLE", "op", "550")
	run("DISABLE", "group", "550")
	run("ENABLE", "missing", "550")
	run("ENABLE", "../op", "550")
	for _, cmd := range []string{"ENABLE", "ENABLE", "DISABLE", "DISABLE"} {
		run(cmd, "normal", "200")
		u, err := user.LoadUser("normal", nil)
		if err != nil || u.IsDisabled() != (cmd == "DISABLE") || !u.HasFlag("3") || u.UploadSlots != 6 || strings.Count(u.Flags, "6") > 1 {
			t.Fatal(cmd, err)
		}
	}
}
