package user

import "testing"

func TestIPAndIdentMustMatchSameRule(t *testing.T) {
	u := &User{IPs: []string{"alice@192.0.2.0/24", "bob@198.51.100.*", "*@2001:db8::/32"}}
	for _, tc := range []struct {
		ip, ident string
		want      bool
	}{
		{"192.0.2.1", "alice", true}, {"192.0.2.1", "bob", false}, {"192.0.2.1", "", false},
		{"198.51.100.1", "bob", true}, {"2001:db8::1", "", true}, {"203.0.113.1", "alice", false},
	} {
		if got := u.IPAllowedWithIdent(tc.ip, tc.ident); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}
