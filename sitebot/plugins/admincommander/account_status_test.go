package admincommander

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"weaveftpd/sitebot/internal/event"
)

func TestAccountStatusStaff(t *testing.T) {
	p := New()
	p.staffUsersDir = t.TempDir()
	for name, group := range map[string]string{"admin": "Admin", "op": "SiteOP", "regular": "iND"} {
		if err := os.WriteFile(filepath.Join(p.staffUsersDir, name), []byte("FLAGS 3\nGROUP "+group+" 0\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ actor, args, want string }{
		{"admin", "disable op", "protected SiteOP"},
		{"admin", "enable op", "protected SiteOP"},
		{"regular", "disable admin", "Linked Admin"},
		{"admin", "enable regular -1", "Usage:"},
	} {
		evt := &event.Event{Type: event.EventCommand, InvitedUser: tc.actor,
			Data: map[string]string{"channel": "#weaveftpd-staff", "command": "site", "args": tc.args}}
		out, err := p.OnEvent(evt)
		if err != nil || len(out) != 1 || !strings.Contains(out[0].Text, tc.want) {
			t.Fatal(tc, out, err)
		}
	}
}
