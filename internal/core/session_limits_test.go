package core

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandDeadlines(t *testing.T) {
	now := time.Now()
	s := &Session{Config: &Config{}, StartedAt: now.Add(-10 * time.Second), LastCommandAt: now.Add(-5 * time.Second)}
	if got := s.commandReadDeadline(now); !got.Equal(s.StartedAt.Add(time.Minute)) {
		t.Fatal(got)
	}
	s.IsLogged = true
	if got := s.commandReadDeadline(now); !got.Equal(s.LastCommandAt.Add(15 * time.Minute)) {
		t.Fatal(got)
	}
	s.Config.IdleTimeout = -1
	if !s.commandReadDeadline(now).IsZero() {
		t.Fatal("disable ignored")
	}
}

func TestUnauthenticatedConnectionTimesOut(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() { HandleSession(server, nil, &Config{LoginTimeout: 1}, nil, nil); close(done) }()
	_ = client.SetReadDeadline(time.Now().Add(4 * time.Second))
	r := bufio.NewReader(client)
	for i := 0; i < 2; i++ {
		if _, err := r.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	line, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "421 ") {
		t.Fatalf("%q %v", line, err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler leaked")
	}
}

func TestGroupCacheReturnsCopiesAndDetectsReplacement(t *testing.T) {
	p := filepath.Join(t.TempDir(), "group")
	if err := os.WriteFile(p, []byte("old:x:12:\n"), 0600); err != nil {
		t.Fatal(err)
	}
	g := LoadGroupFile(p)
	g["old"] = 99
	if LoadGroupFile(p)["old"] != 12 {
		t.Fatal("cache mutated")
	}
	if err := atomicWriteFile(p, []byte("new:x:13:\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if LoadGroupFile(p)["new"] != 13 {
		t.Fatal("stale group cache")
	}
}

func TestPortRejectsPrivilegedPorts(t *testing.T) {
	for _, v := range []string{"192,0,2,1,0,0", "192,0,2,1,0,21", "192,0,2,1,3,255"} {
		if _, _, err := parsePortTarget(v); err == nil {
			t.Fatal(v)
		}
	}
	if _, _, err := parsePortTarget("192,0,2,1,4,0"); err != nil {
		t.Fatal(err)
	}
}

func TestAccountingSurvivesTransferReset(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	s := &Session{}
	s.beginTransfer("download", "/file")
	c := trackTransferConn(s, server, "download").(*bandwidthTrackingConn)
	go client.Read(make([]byte, 3))
	if _, err := c.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	s.endTransfer()
	if c.written.Load() != 3 {
		t.Fatal("lost partial transfer bytes")
	}
}
