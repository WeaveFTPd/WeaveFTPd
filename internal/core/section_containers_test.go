package core

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSectionContainerFTPCommands(t *testing.T) {
	for _, cmd := range []string{"MKD", "RNTO", "PRET", "STOR"} {
		t.Run(cmd, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			server.SetDeadline(time.Now().Add(3 * time.Second))
			client.SetDeadline(time.Now().Add(3 * time.Second))
			s := &Session{Conn: server, Config: &Config{SectionContainers: []string{"/FOREIGN"}, Sections: []string{"/FOREIGN/X265-FOREIGN"}}, CurrentDir: "/", RenameFrom: "/old", ActiveAddr: "127.0.0.1:1"}
			args := []string{"/FOREIGN/X265-HD-FOREIGN/Release"}
			if cmd == "PRET" {
				args = []string{"STOR", args[0] + "/data.rar"}
			}
			done := make(chan struct{})
			go func() { defer close(done); s.processCommand(cmd, args, nil) }()
			line, err := bufio.NewReader(client).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			<-done
			if !strings.HasPrefix(line, "550 unconfigured section below /FOREIGN") {
				t.Fatal(line)
			}
		})
	}
}

func TestSectionContainers(t *testing.T) {
	cfg := Config{SectionContainers: []string{"/FOREIGN"}, Sections: []string{"/FOREIGN", "/FOREIGN/X265-FOREIGN", "/FOREIGN/TV-NL", "/TV-1080P"}}
	for _, p := range []string{"/FOREIGN/X265-FOREIGN", "/FOREIGN/X265-FOREIGN/Release/Sample/video.mkv", "/FOREIGN/TV-NL/Release", "/TV-1080P/Release", "/FOREIGN-other/Release"} {
		if err := cfg.ValidateSectionWritePath(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	for _, p := range []string{"/FOREIGN/X265-HD-FOREIGN", "/FOREIGN/X265-HD-FOREIGN/Release/data.rar", "/FOREIGN/X265-FOREIGN-extra/Release", "/foreign/UNKNOWN/Release", "/FOREIGN/file.nfo", "/FOREIGN/TV-NL/../UNKNOWN/Release"} {
		if err := cfg.ValidateSectionWritePath(p); err == nil {
			t.Fatalf("accepted %s", p)
		}
	}
	cfg.SectionContainers = nil
	if err := cfg.ValidateSectionWritePath("/FOREIGN/UNKNOWN/Release"); err != nil {
		t.Fatal("legacy behavior changed", err)
	}
}
