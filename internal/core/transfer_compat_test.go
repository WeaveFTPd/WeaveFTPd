package core

import (
	"strings"
	"testing"

	"weaveftpd/internal/acl"
	"weaveftpd/internal/user"
)

type replyBridge struct {
	MasterBridge
	pending bool
}

func (*replyBridge) ResolvePath(p string) string       { return p }
func (*replyBridge) FileExists(string) bool            { return true }
func (b *replyBridge) PendingUploadExists(string) bool { return b.pending }
func (b *replyBridge) ListDir(string) []MasterFileEntry {
	return []MasterFileEntry{{Name: "part.rar", Size: 5, UploadPending: b.pending}}
}

func TestTransferReplyCompatibility(t *testing.T) {
	for _, cmd := range []string{"PRET", "STOR"} {
		for _, pending := range []bool{false, true} {
			for mode := 0; mode <= 4; mode++ {
				c := &bufferConn{}
				s := &Session{Conn: c, IsLogged: true, CurrentDir: "/", ActiveAddr: "127.0.0.1:23456",
					User: &user.User{Name: "tester"}, Config: &Config{Mode: "master", XdupeEnabled: true, ACLBasePath: "/"},
					MasterManager: &replyBridge{pending: pending}, XDupeMode: mode,
					ACLEngine: &acl.Engine{RulesByType: map[string][]acl.Rule{
						"upload": {{Type: "upload", Path: "/*", Requirement: &acl.Requirement{Anyone: true}}},
					}}}
				args := []string{"part.rar"}
				if cmd == "PRET" {
					args = []string{"STOR", "part.rar"}
				}
				s.processCommand(cmd, args, nil)
				got := c.String()
				want := "553 File exists.\r\n"
				if pending {
					want = "553 File is being uploaded by another session\r\n"
				}
				if mode > 0 {
					want = "553-X-DUPE: part.rar\r\n" + want
				}
				if got != want {
					t.Fatalf("%s pending=%v mode=%d: got %q want %q", cmd, pending, mode, got, want)
				}
			}
		}
	}
}

func TestTransferReplyDenials(t *testing.T) {
	for cmd, want := range map[string]string{
		"STOR": "553 Error: you have no upload rights for this directory!",
		"RETR": "553 Permission Denied: not allowed to download from this directory!",
	} {
		c := &bufferConn{}
		s := &Session{Conn: c, IsLogged: true, CurrentDir: "/", ActiveAddr: "127.0.0.1:23456",
			User: &user.User{Name: "tester"}, Config: &Config{ACLBasePath: "/"}, ACLEngine: &acl.Engine{}}
		s.processCommand(cmd, []string{"part.rar"}, nil)
		if c.String() != want+"\r\n" {
			t.Errorf("%s: %q", cmd, c.String())
		}
	}
	for size, want := range map[int64]string{-1: "553 Error: cannot resume non-existent file.\r\n", 4: "553 Error: restart point exceeds file size.\r\n", 5: "", 6: ""} {
		var out strings.Builder
		if checkUploadRestart(&out, 5, size) != (want == "") || out.String() != want {
			t.Errorf("size=%d: %q", size, out.String())
		}
	}
}
