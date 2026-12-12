package core

import (
	"bytes"
	"net"
	"strings"
	"testing"
)

type protocolTestConn struct {
	net.Conn
	out    bytes.Buffer
	writes int
}

func (c *protocolTestConn) Write(p []byte) (int, error) { c.writes++; return c.out.Write(p) }
func (c *protocolTestConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2121}
}
func (c *protocolTestConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 12345}
}

func TestExtendedDataSyntaxAndSecurity(t *testing.T) {
	for _, tc := range []struct {
		s    string
		code int
	}{
		{"|1|192.0.2.1|1024|", 0}, {"|2|2001:db8::1|50000|", 0},
		{"|3|192.0.2.1|50000|", 522}, {"|1|::1|50000|", 501},
		{"|2|192.0.2.1|50000|", 501}, {"|1|192.0.2.1|21|", 501},
		{"|1|192.0.2.1|65536|", 501}, {"|1|192.0.2.1|50000|junk", 501},
	} {
		_, _, code := parseEPRT(tc.s)
		if code != tc.code {
			t.Fatalf("%s: %d", tc.s, code)
		}
	}
	s := &Session{Conn: &protocolTestConn{}, Config: &Config{RestrictDataPeer: true}}
	if !s.dataIPAllowed(net.ParseIP("192.0.2.10")) || s.dataIPAllowed(net.ParseIP("192.0.2.11")) {
		t.Fatal("strict peer policy")
	}
	s.Config.RestrictDataPeer = false
	if !s.dataIPAllowed(net.ParseIP("192.0.2.11")) {
		t.Fatal("FXP compatibility")
	}
	for _, ip := range []string{"127.0.0.1", "0.0.0.0", "224.0.0.1", "169.254.1.1", "::1", "ff02::1", "fe80::1"} {
		if !shouldRejectPortTarget(net.ParseIP("192.0.2.10"), net.ParseIP(ip)) {
			t.Fatalf("unsafe target %s", ip)
		}
	}
}

func TestEPSVListenerAndAll(t *testing.T) {
	c := &protocolTestConn{}
	s := &Session{Conn: c, Config: &Config{}, PretCmd: "LIST"}
	s.handleEPSV(nil)
	if s.DataListen == nil || !strings.HasPrefix(c.out.String(), "229 ") {
		t.Fatalf("%s", c.out.String())
	}
	s.handleEPSV([]string{"ALL"})
	if s.DataListen != nil || !s.epsvOnly {
		t.Fatal("EPSV ALL must clear listener")
	}
	for _, cmd := range []string{"PORT", "PASV", "CPSV", "EPRT"} {
		c.out.Reset()
		s.processCommand(cmd, nil, nil)
		if !strings.HasPrefix(c.out.String(), "501 ") {
			t.Fatalf("%s accepted", cmd)
		}
	}
}

func TestFEATSingleWrite(t *testing.T) {
	c := &protocolTestConn{}
	s := &Session{Conn: c, Config: &Config{TLSEnabled: true}}
	s.processCommand("FEAT", nil, nil)
	if c.writes != 1 || !strings.Contains(c.out.String(), " EPSV\r\n") || !strings.HasSuffix(c.out.String(), "211 End\r\n") {
		t.Fatalf("writes=%d %s", c.writes, c.out.String())
	}
}
