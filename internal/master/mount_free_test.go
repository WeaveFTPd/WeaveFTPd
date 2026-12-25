package master

import (
	"testing"
	"time"

	"weaveftpd/internal/protocol"
)

func TestMountFree(t *testing.T) {
	sm := NewSlaveManager("127.0.0.1", 1099, false, "", "", time.Minute)
	b := &Bridge{sm: sm}
	add := func(name, mount string, free int64, online bool) {
		s := NewRemoteSlave(name, nil, nil, time.Minute, nil)
		s.online.Store(online)
		s.diskStatus = protocol.DiskStatus{SpaceCapacity: 1000, SpaceAvailable: free}
		if mount != "" {
			s.diskStatus.Roots = []protocol.RootDiskStatus{{MountPath: mount, SpaceCapacity: 1000, SpaceAvailable: free}}
		}
		sm.slaves[name] = s
	}
	add("legacy", "", 15, true)
	if n, ok := b.FreeSpaceForPath("/"); !ok || n != 15 {
		t.Fatal(n, ok)
	}
	add("primary", "/", 750, true)
	add("a", "/Shelf", 20, true)
	add("b", "Shelf/", 40, true)
	add("c", "/Shelf/Deep", 0, true)
	add("offline", "/Shelf", 100, false)
	for dir, want := range map[string]int64{
		"/": 750, "/tv/show": 750, "/Shelf2": 750, "/Shelf": 60,
		"/Shelf/Album": 60, "/Shelf/Deep/R": 0, "/Shelf/Deep/../Album": 60,
	} {
		if n, ok := b.FreeSpaceForPath(dir); !ok || n != want {
			t.Errorf("%s: got %d,%v want %d", dir, n, ok, want)
		}
	}
	if n, _, ok := b.GetAggregateDiskUsage(); !ok || n != 825 {
		t.Fatal(n, ok)
	}
}
