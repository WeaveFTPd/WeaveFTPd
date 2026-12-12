package free

import (
	"strings"
	"testing"

	"weaveftpd/sitebot/internal/event"
)

func TestGroupedTotalExcludesHiddenRoots(t *testing.T) {
	for _, raw := range []bool{false, true} {
		p := New()
		p.showSlaveLines = raw
		p.groups = []namedGroup{{Name: "RACE", MountPaths: []string{"/"}}, {Name: "ARCHIVE", Paths: []string{"/disk1"}}}
		p.slaves = map[string]diskStatus{"LOCAL": {Name: "LOCAL", Free: 30, Total: 300, Roots: []diskRootStatus{
			{Path: "/race", MountPath: "/", Free: 10, Total: 100},
			{Path: "/disk1", MountPath: "/ARCHIVE", Free: 5, Total: 50},
			{Path: "/unmounted", MountPath: "/ARCHIVE", Free: 15, Total: 150},
		}}}
		out := p.show(&event.Event{Data: map[string]string{"channel": "#test"}})
		want := "15B free / 150B total"
		if raw {
			want = "30B free / 300B total"
		}
		last := out[len(out)-1].Text
		if !strings.Contains(last, "TOTAL") || !strings.Contains(strings.Join(strings.Fields(last), " "), want) {
			t.Fatalf("raw=%v: %s", raw, last)
		}
	}
}

func TestGroupTotalOverlapsAndMultipleSlaves(t *testing.T) {
	root := diskRootStatus{Path: "/disk", MountPath: "/ARCHIVE", Free: 10, Total: 100}
	statuses := []diskStatus{{Name: "A", Roots: []diskRootStatus{root, root}}, {Name: "B", Roots: []diskRootStatus{root}}}
	groups := []namedGroup{{Name: "by path", Paths: []string{"/disk"}}, {Name: "by mount", MountPaths: []string{"/ARCHIVE"}}}
	f, c := aggregateGroupTotal(statuses, groups)
	if f != 20 || c != 200 {
		t.Fatalf("got %d/%d", f, c)
	}
	f, c = aggregateGroupTotal(statuses, []namedGroup{{Paths: []string{"/missing"}}})
	if f != 0 || c != 0 {
		t.Fatalf("unmatched roots included: %d/%d", f, c)
	}
}
