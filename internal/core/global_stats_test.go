package core

import (
	"strings"
	"testing"

	"weaveftpd/internal/user"
)

type freeSpaceBridge struct {
	MasterBridge
	free int64
}

func (b freeSpaceBridge) GetAggregateDiskUsage() (int64, int64, bool) {
	return b.free, 4 << 40, true
}

func TestGlobalStatsTransferUnits(t *testing.T) {
	conn := &protocolTestConn{}
	s := &Session{Conn: conn, Config: &Config{Mode: "master"}, MasterManager: freeSpaceBridge{free: 2 << 30}, User: &user.User{}}
	s.User.AllUp.Bytes = 3 << 40
	s.User.AllDn.Bytes = 512 << 20
	s.showGlobalStats("230", false)
	if !strings.HasPrefix(conn.out.String(), "230- [Ul: 3.00TiB] [Dl: 512.0MiB] [Free: 2.00GiB]\r\n") {
		t.Fatal(conn.out.String())
	}
}

func TestGlobalStatsFreeSpace(t *testing.T) {
	for _, tc := range []struct {
		free int64
		want string
	}{
		{0, "0B"},
		{1 << 20, "1.0MiB"},
		{1023 << 20, "1023.0MiB"},
		{1 << 30, "1.00GiB"},
		{1023 << 30, "1023.00GiB"},
		{1 << 40, "1.00TiB"},
		{2486224 << 20, "2.37TiB"},
	} {
		conn := &protocolTestConn{}
		s := &Session{Conn: conn, Config: &Config{Mode: "master"}, MasterManager: freeSpaceBridge{free: tc.free}}
		s.showGlobalStats("230", false)
		if !strings.Contains(conn.out.String(), "[Free: "+tc.want+"]\r\n") {
			t.Errorf("%d bytes: want %s, got %q", tc.free, tc.want, conn.out.String())
		}
	}
}
