package spacekeeper

import (
	"os"
	"path"
	"strings"
	"testing"
	"time"
	"weaveftpd/internal/plugin"
	"weaveftpd/internal/timeutil"
)

type requestBridge struct {
	testPoolBridge
	pending []plugin.RequestRecord
	fills   []plugin.RequestFillRecord
}

func (b *requestBridge) GetRequestData(string) ([]plugin.RequestRecord, []plugin.RequestFillRecord) {
	return b.pending, b.fills
}

func TestFilledArchive(t *testing.T) {
	for _, tc := range []string{"direct", "nested", "early", "changed", "open", "active", "ambiguous", "missing record", "empty", "collision", "symlink", "unknown", "dry", "bad route", "overlap", "disabled", "vfs failure", "evict"} {
		t.Run(tc, func(t *testing.T) {
			base := t.TempDir()
			input, output := base+"/in", base+"/out"
			now := time.Now().Add(8 * time.Hour)
			name := "Movie.1080p-G"
			wrap := "/live/orders/Done-" + name
			from := wrap
			if tc == "nested" || tc == "ambiguous" {
				from += "/" + name
			}
			src := input + strings.TrimPrefix(from, "/live")
			dest := "/vault/movies/" + name
			dst := output + "/movies/" + name
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.MkdirAll(src, 0755))
			must(os.MkdirAll(output+"/movies/old", 0755))
			must(os.WriteFile(output+"/movies/old/file", []byte("an older file"), 0644))
			if tc != "empty" {
				must(os.WriteFile(src+"/part", []byte("data"), 0644))
			}
			if tc == "collision" {
				must(os.MkdirAll(dst, 0755))
				must(os.WriteFile(dst+"/part", []byte("keep"), 0644))
			}
			if tc == "symlink" {
				must(os.Symlink(output, src+"/link"))
			}
			if tc == "ambiguous" {
				must(os.WriteFile(path.Dir(src)+"/extra", []byte("keep"), 0644))
			}
			if tc == "changed" {
				must(os.Chtimes(src, now, now))
			}
			if tc == "active" {
				f, e := os.Open(src + "/part")
				must(e)
				defer f.Close()
			}
			age := 7 * time.Hour
			if tc == "early" {
				age = 5 * time.Hour
			}
			b := &requestBridge{fills: []plugin.RequestFillRecord{{Release: name, Date: now.Add(-age).In(timeutil.Location()).Format("2006-01-02 15:04")}}}
			b.exists = map[string]bool{from: true, "/vault/movies/old": true}
			b.exists[wrap] = true
			b.fail = tc == "vfs failure"
			if tc == "open" {
				b.pending = []plugin.RequestRecord{{Release: name}}
			}
			if tc == "missing record" {
				b.fills = nil
			}
			s := plugin.SlaveState{Name: "local", Available: true, Roots: []plugin.SlaveRootState{{Path: input, MountPath: "/live"}, {Path: output, MountPath: "/vault"}}}
			h := New()
			h.svc = &plugin.Services{Bridge: b, ListSlaveStates: func() []plugin.SlaveState { return []plugin.SlaveState{s} }, ListActiveSessions: func() []plugin.ActiveSession { return nil }}
			h.rules = []rule{{Slave: "local", Name: "films", Action: "archive_oldest", Paths: []string{"/live/movies/*"}, WatchMountPath: "/live", Destination: "/vault/movies", MinAge: time.Hour, SkipActiveRaces: true, TriggerFreeBytes: 50, TargetFreeBytes: 100}}
			h.enableArchive = true
			h.enableFreeSpace = true
			h.dryRun = tc == "dry"
			route := map[string]any{"match": "1080P", "rule": "films"}
			if tc == "unknown" {
				route["match"] = "2160"
			}
			if tc == "bad route" {
				route["rule"] = "other"
			}
			q := map[string]any{"dir": "/live/orders", "prefix": "Done-", "enabled": tc != "disabled", "after_hours": 6, "routes": []any{route}}
			if tc == "overlap" {
				q["dir"] = "/live/movies"
			}
			var err error
			h.pool, err = parsePool(map[string]any{"source_root": input, "mount_path": "/vault", "roots": []any{output}, "reserve_bytes": 10, "execute": !h.dryRun, "filled_requests": q}, h.rules)
			if tc == "bad route" || tc == "overlap" {
				if err == nil {
					t.Fatal("invalid configuration accepted")
				}
				return
			}
			must(err)
			if tc == "nested" {
				h.pool.cacheDB = base + "/planner.sqlite"
				h.pool.protect = 2
			}
			h.pool.readDisk = func(root string) (poolDisk, uint64, error) {
				if root == input {
					return poolDisk{input, 150, 200}, 10001, nil
				}
				free := int64(100)
				if tc == "evict" && b.exists["/vault/movies/old"] {
					free = 12
				}
				return poolDisk{output, free, 200}, 10002, nil
			}
			msg, err := h.pool.compare(h, s, now)
			if tc == "vfs failure" || tc == "symlink" {
				if err == nil {
					t.Fatal("unsafe or failed move was accepted")
				}
				if tc == "symlink" && !strings.Contains(err.Error(), "unsafe entry") {
					t.Fatal(err)
				}
			} else {
				must(err)
			}
			if tc == "direct" || tc == "nested" || tc == "evict" {
				if tc == "nested" {
					restarted := archivePool{cacheDB: h.pool.cacheDB}
					held, e := restarted.protectedRequests(now)
					must(e)
					if len(held) != 1 || held[0] != dest {
						t.Fatal(held)
					}
					held, e = restarted.protectedRequests(now.Add(48 * time.Hour))
					must(e)
					if len(held) != 0 {
						t.Fatal(held)
					}
				}
				data, e := os.ReadFile(dst + "/part")
				must(e)
				if string(data) != "data" || b.exists[wrap] || !b.exists[dest] {
					t.Fatalf("bad move: %s %v", msg, b.exists)
				}
				if _, e := os.Lstat(input + strings.TrimPrefix(wrap, "/live")); !os.IsNotExist(e) {
					t.Fatal("wrapper remains")
				}
				return
			}
			if b.moved != "" || !b.exists[from] || !b.exists["/vault/movies/old"] {
				t.Fatal(msg)
			}
			if tc != "empty" {
				data, e := os.ReadFile(src + "/part")
				must(e)
				if string(data) != "data" {
					t.Fatal("source changed")
				}
			}
			if tc == "collision" {
				data, e := os.ReadFile(dst + "/part")
				must(e)
				if string(data) != "keep" {
					t.Fatal("overwritten")
				}
			}
			if tc == "dry" && !strings.Contains(msg, "would archive") {
				t.Fatal(msg)
			}
		})
	}
}
