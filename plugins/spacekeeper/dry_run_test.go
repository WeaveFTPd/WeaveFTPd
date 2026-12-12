package spacekeeper

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"weaveftpd/internal/plugin"
)

func TestDryRunDoesNotMutate(t *testing.T) {
	for _, action := range []string{"archive_oldest", "delete_oldest"} {
		t.Run(action, func(t *testing.T) {
			now := time.Now()
			bridge := &testBridge{tree: map[string][]plugin.FileEntry{
				"/TV":         {{Name: "release", IsDir: true, ModTime: now.Add(-time.Hour).Unix()}},
				"/TV/release": {{Name: "data.rar", Size: 100, Slave: "LOCAL"}},
			}}
			h := New()
			h.dryRun = true
			h.svc = &plugin.Services{Bridge: bridge, ListSlaveStates: func() []plugin.SlaveState {
				return []plugin.SlaveState{{Name: "LOCAL", Available: true, FreeBytes: 1}}
			}}
			h.rules = []rule{{Name: "test", Slave: "LOCAL", Action: action, Paths: []string{"/TV/*"}, Destination: "/ARCHiVE/TV", TriggerFreeBytes: 50, TargetFreeBytes: 200, MaxActions: 3}}
			var output bytes.Buffer
			old := log.Writer()
			log.SetOutput(&output)
			defer log.SetOutput(old)
			h.evaluate(now)
			h.wg.Wait()
			if len(bridge.deleted) != 0 || len(h.inflight) != 0 || h.archiveActive != 0 {
				t.Fatal("dry run mutated state")
			}
			if !strings.Contains(output.String(), "DRY-RUN") || strings.Count(output.String(), "would ") != 1 {
				t.Fatalf("unexpected preview: %s", output.String())
			}
			if action == "archive_oldest" && !strings.Contains(output.String(), "/ARCHiVE/TV/release") {
				t.Fatal("missing destination")
			}
		})
	}
}

func TestDryRunConfig(t *testing.T) {
	h := New()
	if err := h.Init(nil, map[string]interface{}{"dry_run": true}); err != nil {
		t.Fatal(err)
	}
	if !h.dryRun {
		t.Fatal("dry_run setting ignored")
	}
	if New().dryRun {
		t.Fatal("legacy behavior changed")
	}
}
