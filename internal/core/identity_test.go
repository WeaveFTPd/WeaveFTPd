package core

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"weaveftpd/internal/user"
)

func TestIDNTTrustAndState(t *testing.T) {
	c := &protocolTestConn{}
	s := &Session{Conn: c, Config: &Config{}}
	s.handleIDNT([]string{"name@198.51.100.1:host"})
	if s.idntReceived || !strings.HasPrefix(c.out.String(), "530 ") {
		t.Fatal("untrusted IDNT accepted")
	}
	s.Config.TrustedBouncers = []string{"192.0.2.0/24"}
	c.out.Reset()
	s.handleIDNT([]string{"name@198.51.100.1:host"})
	if !s.idntReceived || s.clientAddressIP() != "198.51.100.1" || s.clientIdent != "name" || c.out.Len() != 0 {
		t.Fatal("trusted IDNT failed or replied")
	}
	s.handleIDNT([]string{"other@203.0.113.1:host"})
	if s.clientAddressIP() != "198.51.100.1" || !strings.HasPrefix(c.out.String(), "503 ") {
		t.Fatal("identity replaced")
	}
	for _, state := range []string{"USER", "logged"} {
		c := &protocolTestConn{}
		s := &Session{Conn: c, Config: &Config{TrustedBouncers: []string{"192.0.2.10"}}}
		if state == "USER" {
			s.PendingUser = "somebody"
		} else {
			s.IsLogged = true
		}
		s.handleIDNT([]string{"name@198.51.100.1:host"})
		if s.idntReceived || !strings.HasPrefix(c.out.String(), "503 ") {
			t.Fatal(state)
		}
	}
}

func TestIDNTRequiresIdentityBeforeUSER(t *testing.T) {
	c := &protocolTestConn{}
	s := &Session{Conn: c, Config: &Config{TrustedBouncers: []string{"192.0.2.10"}}}
	s.processCommand("USER", []string{"test"}, nil)
	if s.PendingUser != "" || !strings.HasPrefix(c.out.String(), "530 ") {
		t.Fatal("trusted transport used as user identity")
	}
}

func TestIdentityParsers(t *testing.T) {
	for _, arg := range []string{"name@192.0.2.1:host", `name@2001:db8::1:2001\x3Adb8\x3A\x3A1`, "*@192.0.2.1:host", "name@[2001:db8::1]:host"} {
		if _, _, err := parseIDNT(arg); err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
	}
	for _, arg := range []string{"name@hostname:host", "name@0.0.0.0:host", "name@224.0.0.1:host", "name@192.0.2.1:", "name@192.0.2.1:host\r\nUSER root", "name@192.0.2.1"} {
		if _, _, err := parseIDNT(arg); err == nil {
			t.Fatalf("accepted %q", arg)
		}
	}
	if ident, err := parseIdentResponse("1234, 21 : USERID : UNIX : alice\r\n", "1234", "21"); err != nil || ident != "alice" {
		t.Fatal(ident, err)
	}
	for _, line := range []string{"4321,21:USERID:UNIX:alice", "1234,21:ERROR:NO-USER", "1234,21:USERID:UNIX:alice\nUSER root"} {
		if _, err := parseIdentResponse(line, "1234", "21"); err == nil {
			t.Fatal(line)
		}
	}
	for _, entry := range []string{"*", "0.0.0.0/0", "::/0", "example.org"} {
		if validTrustedBouncer(entry) {
			t.Fatal(entry)
		}
	}
}

func TestLoginIdentityFailsClosed(t *testing.T) {
	s := &Session{Conn: &protocolTestConn{}, Config: &Config{}, User: &user.User{IPs: []string{"alice@198.51.100.0/24"}}}
	if s.loginIdentityAllowed("198.51.100.1") {
		t.Fatal("missing ident accepted")
	}
	s.idntReceived = true
	s.Config.TrustedBouncers = []string{"192.0.2.10"}
	s.clientIdent = "alice"
	if !s.loginIdentityAllowed("198.51.100.1") || s.loginIdentityAllowed("203.0.113.1") {
		t.Fatal("host and ident not checked together")
	}
}

func TestIdentExchangeTimeoutAndReply(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        bool
	}{
		{"valid", "1234, 21 : USERID : UNIX : alice\r\n", true},
		{"wrong ports", "1235, 21 : USERID : UNIX : alice\r\n", false},
		{"oversized", strings.Repeat("a", 2048), false},
		{"silent", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer server.Close()
				r := bufio.NewReader(server)
				_, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if tc.reply == "" {
					_, _ = r.ReadString('\n')
				} else {
					fmt.Fprint(server, tc.reply)
				}
			}()
			ident, err := exchangeIdent(client, "1234", "21", time.Now().Add(100*time.Millisecond))
			client.Close()
			<-done
			if (err == nil) != tc.want || (tc.want && ident != "alice") {
				t.Fatalf("ident=%q err=%v", ident, err)
			}
		})
	}
}

func TestUnauthenticatedCommandsRejected(t *testing.T) {
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() { HandleSession(server, nil, &Config{LoginTimeout: 5}, nil, nil); close(done) }()
	defer client.Close()
	client.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(client)
	for i := 0; i < 2; i++ {
		if _, err := r.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range []string{"SITE USERS", "RETR /file", "STOR /file", "PASV", "EPSV", "CWD /"} {
		fmt.Fprintf(client, "%s\r\n", cmd)
		line, err := r.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "530 ") {
			t.Fatalf("%s: %q %v", cmd, line, err)
		}
	}
	client.Close()
	<-done
}

func TestIDNTSnapshotConcurrent(t *testing.T) {
	s := &Session{Conn: &protocolTestConn{}, Config: &Config{TrustedBouncers: []string{"192.0.2.10"}}}
	id := registerSession(s)
	defer unregisterSession(id)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			listActiveSessions()
		}
	}()
	s.handleIDNT([]string{"name@198.51.100.1:host"})
	wg.Wait()
	for _, snap := range listActiveSessions() {
		if snap.ID == id && snap.Remote != "198.51.100.1:0" {
			t.Fatal(snap.Remote)
		}
	}
}
