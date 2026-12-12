package user

import "testing"

func TestIPAllowedCIDR(t *testing.T) {
	u := &User{IPs: []string{"*@192.0.2.0/24", "2001:db8::/32"}}
	for _, ip := range []string{"192.0.2.5", "2001:db8::1"} {
		if !u.IPAllowed(ip) {
			t.Fatal(ip)
		}
	}
	for _, ip := range []string{"192.0.3.5", "2001:db9::1", "bad"} {
		if u.IPAllowed(ip) {
			t.Fatal(ip)
		}
	}
}
