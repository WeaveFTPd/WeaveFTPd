package spacekeeper

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"weaveftpd/internal/plugin"
)

func TestBusyRate(t *testing.T) {
	h := New()
	h.pool = &archivePool{copyRate: 150, busyRate: 75}
	calls := 0
	h.svc = &plugin.Services{ListActiveSessions: func() []plugin.ActiveSession {
		calls++
		return []plugin.ActiveSession{{LoggedIn: true, TransferPath: "/live/upload"}}
	}}
	c := copyPacer{h: h, buf: make([]byte, 4096)}
	n, err := c.copy(io.Discard, bytes.NewReader(make([]byte, 128<<10)))
	if err != nil || n != 128<<10 || c.rate != 75 || calls != 1 {
		t.Fatal(n, err, c.rate, calls)
	}
}

type concurrentBridge struct {
	testPoolBridge
	arrived  chan string
	release  chan struct{}
	failPath string
}

func (b *concurrentBridge) VFSMoveOnly(src, dst, slave string) error {
	b.arrived <- src
	select {
	case <-b.release:
	case <-time.After(5 * time.Second):
		return errors.New("copies did not overlap")
	}
	if src == b.failPath {
		return errors.New("VFS unavailable")
	}
	return nil
}

func TestParallelPool(t *testing.T) {
	for _, fail := range []string{"", "/hot/books/A", "evict", "turbo"} {
		t.Run("fail="+fail, func(t *testing.T) {
			in, a, b := t.TempDir(), t.TempDir(), t.TempDir()
			bridge := &concurrentBridge{arrived: make(chan string, 5), release: make(chan struct{}), failPath: fail}
			bridge.exists = map[string]bool{}
			for _, name := range []string{"A", "B", "C", "D", "E"} {
				dir := in + "/books/" + name
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dir+"/data", bytes.Repeat([]byte(name), int(name[0]-'A')+1), 0600); err != nil {
					t.Fatal(err)
				}
				when := time.Now().Add(time.Duration(name[0]-'A') * time.Minute)
				if err := os.Chtimes(dir, when, when); err != nil {
					t.Fatal(err)
				}
				bridge.exists["/hot/books/"+name] = true
			}
			s := plugin.SlaveState{Name: "storage", Available: true, Roots: []plugin.SlaveRootState{
				{Path: in, MountPath: "/hot"}, {Path: a, MountPath: "/cold"}, {Path: b, MountPath: "/cold"},
			}}
			h := New()
			h.dryRun = false
			h.enableArchive = true
			if fail == "evict" || fail == "turbo" {
				h.enableFreeSpace = true
				for _, old := range []string{a + "/books/Busy", b + "/books/Other"} {
					if err := os.MkdirAll(old, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(old+"/data", []byte("old!"), 0600); err != nil {
						t.Fatal(err)
					}
					bridge.exists["/cold/books/"+path.Base(old)] = true
				}
			}
			h.svc = &plugin.Services{Bridge: bridge, ListSlaveStates: func() []plugin.SlaveState { return []plugin.SlaveState{s} }, ListActiveSessions: func() []plugin.ActiveSession { return nil }}
			h.rules = []rule{{Name: "books", Action: "archive_oldest", Slave: "storage", WatchMountPath: "/hot", Paths: []string{"/hot/books/*"}, Destination: "/cold/books", TriggerFreeBytes: 50, TargetFreeBytes: 100, MinAge: time.Hour, SkipActiveRaces: true}}
			cfg := map[string]any{"source_root": in, "mount_path": "/cold", "roots": []any{a, b}, "reserve_bytes": int64(10), "batch_size": 2, "parallel_copies": 2, "execute": true}
			roots := []string{a, b}
			if fail == "turbo" {
				roots = append(roots, t.TempDir(), t.TempDir())
				cfg["max_deletes_per_move"] = 1
				for _, root := range roots[2:] {
					s.Roots = append(s.Roots, plugin.SlaveRootState{Path: root, MountPath: "/cold"})
				}
				cfg["roots"] = roots
				cfg["turbo_parallel_copies"], cfg["turbo_below_bytes"], cfg["batch_size"] = 4, 20, 4
			}
			p, err := parsePool(cfg, h.rules)
			if err != nil {
				t.Fatal(err)
			}
			h.pool = p
			if p.slots(10) != len(roots) || p.slots(20) != 2 {
				t.Fatal("wrong turbo threshold")
			}
			p.readDisk = func(root string) (poolDisk, uint64, error) {
				for i, extra := range roots[2:] {
					if root == extra {
						return poolDisk{root, 90, 200}, uint64(4 + i), nil
					}
				}
				if root == in {
					return poolDisk{in, 10, 200}, 1, nil
				}
				if root == a {
					if fail == "evict" {
						return poolDisk{a, 11, 200}, 2, nil
					}
					return poolDisk{a, 150, 200}, 2, nil
				}
				if fail == "evict" || fail == "turbo" {
					if _, err := os.Stat(b + "/books/Other"); err == nil {
						return poolDisk{b, 10, 200}, 3, nil
					}
				}
				return poolDisk{b, 120, 200}, 3, nil
			}
			p.postpone(a, time.Now())
			_, disks, err := p.mounts(s)
			if err != nil || disks[0].total != 0 || disks[0].free != 0 || disks[1].total != 200 {
				t.Fatal("disk cooldown", disks, err)
			}
			p.deferred[a] = time.Now().Add(-time.Second)
			done := make(chan error, 1)
			go func() { _, err := p.compare(h, s, time.Now().Add(2*time.Hour)); done <- err }()
			seen := map[string]bool{}
			for range roots {
				select {
				case src := <-bridge.arrived:
					seen[src] = true
				case err := <-done:
					t.Fatalf("premature finish: %v", err)
				case <-time.After(6 * time.Second):
					t.Fatal("no concurrent moves")
				}
			}
			close(bridge.release)
			err = <-done
			if len(seen) != len(roots) || (err != nil) != (fail == "/hot/books/A") {
				t.Fatalf("moves=%v error=%v", seen, err)
			}
			if fail == "evict" {
				if _, err := os.Stat(a + "/books/Busy/data"); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(b + "/books/Other"); !os.IsNotExist(err) {
					t.Fatal("idle disk not reclaimed")
				}
			}
			for _, root := range roots {
				files, _ := filepath.Glob(root + "/books/[ABCDE]/data")
				if len(files) != 1 {
					t.Fatal(files)
				}
				name := path.Base(path.Dir(files[0]))
				src := "/hot/books/" + name
				_, e := os.Stat(in + "/books/" + name + "/data")
				if !seen[src] || (e == nil) != (fail == src) {
					t.Fatalf("unexpected source state %s: %v", src, e)
				}
			}
		})
	}
}

func TestDayProtection(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, d := range []string{"0101", "1231", "0231", "0000", "9999"} {
		if eligibleArchiveDay(d, "MMDD", now, 2) {
			t.Fatal(d)
		}
	}
	if !eligibleArchiveDay("1230", "MMDD", now, 2) || eligibleArchiveDay("2027-01-02", "YYYY-MM-DD", now, 2) {
		t.Fatal("date boundary")
	}
}

func TestDayAcrossDisks(t *testing.T) {
	p := archivePool{source: t.TempDir(), sourceMount: "/hot", mount: "/cold", disks: []string{t.TempDir(), t.TempDir()}, datedEviction: "day", protect: 2, maxDeletes: 1}
	h := New()
	h.enableFreeSpace = true
	h.rules = []rule{{Paths: []string{"/hot/audio/*/*"}, Destination: "/cold/audio", DestinationDated: true}}
	now := time.Now()
	date := now.AddDate(0, 0, -5).Format("0102")
	day := "/cold/audio/" + date
	b := &testPoolBridge{testBridge: testBridge{exists: map[string]bool{day: true}}}
	h.svc = &plugin.Services{Bridge: b, ListActiveSessions: func() []plugin.ActiveSession { return nil }}
	var items []poolItem
	for i, root := range p.disks {
		dir := fmt.Sprintf("%s/audio/%s/R%d", root, date, i)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/data", []byte("hello"), 0600); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, poolItem{file: dir, modified: st.ModTime().UnixMilli()})
	}
	disks := []poolDisk{{"a", 1, 100}, {"b", 3, 100}}
	measure := func(v poolItem) int64 { return measureTree(v.file, time.Time{}) }
	old := p.victims(h.rules, items, now, nil, nil)
	if len(old) != 1 || old[0].day == nil {
		t.Fatal(old)
	}
	if _, ok := p.planEviction(disks, 9, old, measure); ok {
		t.Fatal("summed capacity across disks")
	}
	if _, ok := p.planEviction(disks, 8, p.victims(h.rules, items, now, []string{day + "/R0/data"}, nil), measure); ok {
		t.Fatal("active day selected")
	}
	if _, ok := p.planEviction([]poolDisk{{}, disks[1]}, 8, old, measure); ok {
		t.Fatal("busy fragment selected")
	}
	plan, ok := p.planEviction(disks, 8, old, measure)
	if !ok || plan.target != 1 || len(plan.victims) != 1 {
		t.Fatal(plan)
	}
	extra := path.Dir(items[1].file) + "/unexpected"
	if err := os.WriteFile(extra, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if p.evict(h, b, plan.victims[0]) == nil {
		t.Fatal("changed day removed")
	}
	if _, err := os.Stat(items[0].file); err != nil {
		t.Fatal("first fragment removed before preflight")
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if err := p.evict(h, b, plan.victims[0]); err != nil {
		t.Fatal(err)
	}
	for _, v := range items {
		if _, err := os.Stat(path.Dir(v.file)); !os.IsNotExist(err) || b.FileExists(day) {
			t.Fatal("day still present")
		}
	}
}

func TestProtectAllDated(t *testing.T) {
	p := archivePool{mount: "/cold", disks: []string{"/disk"}, datedEviction: "disabled"}
	rules := []rule{{Destination: "/cold/audio", DestinationDated: true}, {Destination: "/cold/video"}}
	items := []poolItem{{file: "/disk/audio/1209/A"}, {file: "/disk/video/B"}}
	got := p.victims(rules, items, time.Now(), nil, nil)
	if len(got) != 1 || got[0].file != items[1].file {
		t.Fatal(got)
	}
}

func TestBusyDisksDoNotConsumeDeleteBudget(t *testing.T) {
	p := archivePool{maxDeletes: 2}
	disks := []poolDisk{{"busy", 0, 0}, {"idle", 10, 100}}
	items := make([]poolItem, 200)
	items = append(items, poolItem{disk: 1}, poolItem{disk: 1, file: "old", size: 5}, poolItem{disk: 1, file: "next", size: 5}, poolItem{disk: 1, file: "new", size: 20})
	measure := func(v poolItem) int64 {
		if v.disk == 0 || v.file == "new" {
			t.Fatal("measured busy disk or exceeded cap")
		}
		return v.size
	}
	plan, ok := p.planEviction(disks, 20, items, measure)
	if !ok || plan.target != 1 || len(plan.victims) != 2 || plan.victims[0].file != "old" || plan.victims[1].file != "next" {
		t.Fatal(plan)
	}
	if _, ok := p.planEviction(disks, 21, items, measure); ok {
		t.Fatal("exceeded deletion limit")
	}
}

func TestCopyReservations(t *testing.T) {
	c := poolCopies{active: map[int]poolItem{0: {file: "/in/A", destination: "/cold/A", size: 12}}}
	disks := []poolDisk{{"first", 100, 200}, {"second", 20, 200}}
	if c.available(disks, 88, 100) || !c.available(disks, 87, 100) || disks[0].free != 0 || disks[1].free != 20 {
		t.Fatal(disks)
	}
	if !c.conflicts(poolItem{file: "/in/A"}) || !c.conflicts(poolItem{destination: "/cold/A"}) || c.conflicts(poolItem{file: "/in/B", destination: "/cold/B"}) {
		t.Fatal("conflict check")
	}
	c.active[1] = poolItem{size: 5}
	if c.available(disks, 83, 100) {
		t.Fatal("pending copies together cover target")
	}
}

func BenchmarkSourceSelection(b *testing.B) {
	input := b.TempDir()
	var items []poolItem
	for i := range 500 {
		dir := fmt.Sprintf("%s/media/release-%04d", input, i)
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		for j := range 10 {
			if err := os.WriteFile(fmt.Sprintf("%s/part%d", dir, j), []byte("x"), 0600); err != nil {
				b.Fatal(err)
			}
		}
		items = append(items, poolItem{file: dir})
	}
	h := New()
	h.rules = []rule{{Paths: []string{"/media/*"}, Destination: "/cold/media"}}
	p := archivePool{source: input, sourceMount: "/"}
	now := time.Now().Add(time.Hour)
	for _, full := range []bool{false, true} {
		b.Run(fmt.Sprintf("walkAll=%t", full), func(b *testing.B) {
			for range b.N {
				total := 0
				for range p.sources(h, items, now, nil, nil, false) {
					total++
					if !full {
						break
					}
				}
				if total == 0 || full && total != len(items) {
					b.Fatal(total)
				}
			}
		})
	}
}

type testPoolBridge struct {
	testBridge
	moved string
	fail  bool
}

func (b *testPoolBridge) VFSMoveOnly(src, dst, slave string) error {
	if b.fail {
		return errors.New("test VFS failure")
	}
	b.moved = src + " -> " + dst
	b.exists[dst] = true
	delete(b.exists, src)
	return nil
}
func (b *testPoolBridge) VFSDeleteOnly(src string) error {
	delete(b.exists, src)
	return b.DeleteFile(src)
}

func TestPoolTransitions(t *testing.T) {
	for _, scenario := range []string{"copy", "evict", "dry", "vfs failure", "at target", "open", "symlink", "conflict", "changed", "unknown root", "no deletes", "same device",
		"retry partial", "retry empty", "retry complete", "retry mismatch", "retry extra", "retry changed", "retry replaced", "retry busy", "retry symlink", "retry missing source", "retry dry", "retry vfs"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			input, output := base+"/a", base+"/z"
			src := input + "/books/0101/Test"
			dst := output + "/library/0101/Test"
			victim := output + "/library/0201/Old"
			write := func(file, data string) {
				if err := os.MkdirAll(path.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write(src+"/part", "new")
			write(src+"/subs/sub", "a")
			write(victim+"/payload", "old data")
			if scenario == "symlink" {
				if err := os.Symlink(victim, src+"/link"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "conflict" {
				write(dst+"/part", "keep")
			}
			if scenario == "open" {
				file, err := os.Open(src + "/part")
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
			}
			const from = "/live/books/0101/Test"
			const to = "/vault/library/0101/Test"
			const old = "/vault/library/0201/Old"
			b := &testPoolBridge{testBridge: testBridge{exists: map[string]bool{from: true, old: true}}, fail: scenario == "vfs failure"}
			s := plugin.SlaveState{Name: "local", Available: true, Roots: []plugin.SlaveRootState{{Path: input, MountPath: "/live"}, {Path: output, MountPath: "/vault"}}}
			if scenario == "unknown root" {
				s.Roots = s.Roots[:1]
			}
			h := New()
			var events []string
			h.svc = &plugin.Services{Bridge: b, ListSlaveStates: func() []plugin.SlaveState { return []plugin.SlaveState{s} }, ListActiveSessions: func() []plugin.ActiveSession { return nil }, EmitEvent: func(_, _, _, _ string, _ int64, _ float64, data map[string]string) {
				events = append(events, data["announce_type"])
				if data["ftp_date"] == "" || data["date_folder"] == "" || strings.Contains(data["destination_label"], output) {
					t.Fatal(data)
				}
			}}
			h.rules = []rule{{Slave: "local", Action: "archive_oldest", Name: "books", Paths: []string{"/live/books/*/*"}, WatchMountPath: "/live", Destination: "/vault/library", DestinationDated: true, MinAge: time.Hour, SkipActiveRaces: true, TriggerFreeBytes: 50, TargetFreeBytes: 100}}
			h.dryRun = scenario == "dry" || scenario == "retry dry"
			h.enableArchive = true
			h.enableFreeSpace = scenario != "no deletes"
			var err error
			h.pool, err = parsePool(map[string]any{"source_root": input, "mount_path": "/vault", "roots": []any{output}, "reserve_bytes": int64(10), "protect_days": 0, "execute": !h.dryRun, "offsite_roots": []any{output}}, h.rules)
			if err != nil {
				t.Fatal(err)
			}
			h.pool.readDisk = func(root string) (poolDisk, uint64, error) {
				if root == input {
					free := int64(10)
					if scenario == "at target" {
						free = 100
					}
					return poolDisk{input, free, 200}, 10001, nil
				}
				if scenario == "at target" {
					t.Fatal("idle pool touched archive disk")
				}
				free := int64(128)
				if (scenario == "evict" || scenario == "no deletes") && b.exists[old] {
					free = 10
				}
				id := uint64(10002)
				if scenario == "same device" {
					id = 10001
				}
				return poolDisk{output, free, 200}, id, nil
			}
			recovery := strings.HasPrefix(scenario, "retry ")
			if scenario == "vfs failure" {
				h.pool.cacheDB = base + "/cache.sqlite"
			}
			if recovery {
				h.pool.cacheDB = base + "/cache.sqlite"
				// Simulate a process dying after mkdir and journal commit. No
				// in-memory job survives into the next evaluation.
				if err := os.MkdirAll(dst, 0755); err != nil {
					t.Fatal(err)
				}
				dest, err := os.OpenRoot(dst)
				if err != nil {
					t.Fatal(err)
				}
				root, m, err := openRelease(src, 4)
				if err != nil {
					t.Fatal(err)
				}
				if err = h.pool.recordCopy(poolItem{file: src, destination: to}, output, m, dest); err != nil {
					t.Fatal(err)
				}
				root.Close()
				dest.Close()
				if scenario != "retry empty" {
					write(dst+"/part", "ne")
				}
				switch scenario {
				case "retry complete":
					write(dst+"/part", "new")
					write(dst+"/subs/sub", "a")
				case "retry mismatch":
					write(dst+"/part", "NO")
				case "retry extra":
					write(dst+"/extra", "keep")
				case "retry changed":
					write(src+"/part", "nev")
					// Same-length writes can share one filesystem clock tick.
					past := time.Now().Add(-time.Minute)
					if err := os.Chtimes(src+"/part", past, past); err != nil {
						t.Fatal(err)
					}
				case "retry replaced":
					if err := os.Rename(dst, base+"/old"); err != nil {
						t.Fatal(err)
					}
					write(dst+"/part", "ne")
				case "retry busy":
					file, err := os.Open(dst + "/part")
					if err != nil {
						t.Fatal(err)
					}
					defer file.Close()
				case "retry symlink":
					if err := os.Symlink(src, dst+"/link"); err != nil {
						t.Fatal(err)
					}
				case "retry missing source":
					if err := os.Rename(src, base+"/saved"); err != nil {
						t.Fatal(err)
					}
				case "retry vfs":
					b.exists[to] = true
				}
			}
			if scenario == "changed" {
				root, m, err := openRelease(src, 4)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				write(src+"/extra", "keep")
				if m.remove(root) == nil {
					t.Fatal("removed changed release")
				}
			} else {
				h.evaluate(time.Now().Add(2 * time.Hour))
				if scenario == "dry" {
					key := h.pool.lastPreview
					h.evaluate(time.Now().Add(2*time.Hour + time.Minute))
					if key == "" || h.pool.lastPreview != key || len(h.pool.deferred) != 0 {
						t.Fatal("unchanged plan incorrectly deferred")
					}
				}
			}
			success := scenario == "copy" || scenario == "evict" || scenario == "retry partial" || scenario == "retry empty" || scenario == "retry complete"
			if recovery {
				db, err := openSectionCache(h.pool.cacheDB)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var pending int
				if err := db.QueryRow("SELECT count(*) FROM spacekeeper_copies").Scan(&pending); err != nil || (pending == 0) != success {
					t.Fatalf("journal count=%d, err=%v, moved=%s", pending, err, b.moved)
				}
				if !success {
					if b.moved != "" {
						t.Fatal(b.moved)
					}
					want := "ne"
					if scenario == "retry mismatch" {
						want = "NO"
					}
					if data, err := os.ReadFile(dst + "/part"); err != nil || string(data) != want {
						t.Fatal("unsafe cleanup", err)
					}
					if scenario != "retry missing source" {
						if _, err := os.Stat(src + "/part"); err != nil {
							t.Fatal(err)
						}
					}
					return
				}
			}
			if success != (b.moved == from+" -> "+to) {
				t.Fatal("wrong VFS result", b.moved)
			}
			if _, err := os.Stat(src); os.IsNotExist(err) != success {
				t.Fatal("unexpected source state", err)
			}
			if success || scenario == "vfs failure" {
				for name, want := range map[string]string{"part": "new", "subs/sub": "a"} {
					data, err := os.ReadFile(dst + "/" + name)
					if err != nil || string(data) != want {
						t.Fatal(string(data), err)
					}
				}
			} else if scenario == "conflict" {
				data, _ := os.ReadFile(dst + "/part")
				if string(data) != "keep" {
					t.Fatal("overwritten")
				}
			} else if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal("unexpected destination")
			}
			if _, err := os.Stat(victim); os.IsNotExist(err) != (scenario == "evict") {
				t.Fatal("victim", err)
			}
			want := ""
			if success {
				want = "SPACEOFFSITE"
			}
			if scenario == "evict" {
				want = "SPACEDELETE SPACEOFFSITE"
			}
			if strings.Join(events, " ") != want {
				t.Fatal(events)
			}
			if scenario == "vfs failure" {
				before, err := os.Stat(dst + "/part")
				if err != nil {
					t.Fatal(err)
				}
				b.fail = false
				h.evaluate(time.Now().Add(4 * time.Hour))
				after, err := os.Stat(dst + "/part")
				if err != nil || !os.SameFile(before, after) || b.moved != from+" -> "+to || len(events) != 1 {
					t.Fatalf("recovery did not reuse verified data: %s %v %v", b.moved, events, err)
				}
				if _, err := os.Stat(src); !os.IsNotExist(err) {
					t.Fatal("source not cleaned up after successful retry")
				}
			}
		})
	}
}

func TestPoolRedirect(t *testing.T) {
	disk := t.TempDir()
	if err := os.Symlink(t.TempDir(), disk+"/section"); err != nil {
		t.Fatal(err)
	}
	if checkDestination(disk, "/section/1218/title") == nil {
		t.Fatal("accepted redirected destination")
	}
}

func TestNoReclaim(t *testing.T) {
	d := poolDisk{"disk", 10, 50}
	if waitReclaim(d, func() (poolDisk, error) { return d, nil }, 0) == nil {
		t.Fatal("ignored stale free space")
	}
}

func TestExamplePool(t *testing.T) {
	data, err := os.ReadFile("archive-pool.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err = yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	h := New()
	if err = h.Init(nil, cfg); err != nil || !h.dryRun || len(h.rules) != 2 {
		t.Fatal(err)
	}
	cfg["dry_run"] = false
	if New().Init(nil, cfg) == nil {
		t.Fatal("implicit execution")
	}
	m := cfg["archive_pool"].(map[string]any)
	m["execute"] = true
	m["inventory_db"] = "/tmp/old.db"
	if New().Init(nil, cfg) == nil {
		t.Fatal("allowed stale inventory")
	}
	delete(m, "inventory_db")
	for _, invalid := range []int{0, 3} {
		m["parallel_copies"] = invalid
		if _, err := parsePool(m, h.rules); err == nil {
			t.Fatalf("allowed parallel_copies=%d", invalid)
		}
	}
	delete(m, "parallel_copies")
	if p, err := parsePool(m, h.rules); err != nil || p.parallel != 1 {
		t.Fatal("expected one copy by default", err)
	}
	m["parallel_copies"] = 2
	m["batch_size"] = 1
	if _, err := parsePool(m, h.rules); err == nil {
		t.Fatal("accepted more workers than batch slots")
	}
	m["batch_size"] = 10
	h.svc = &plugin.Services{Bridge: &testPoolBridge{}, ListActiveSessions: func() []plugin.ActiveSession { return nil }}
	h.pool, err = parsePool(m, h.rules)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.validatePool(cfg); err != nil {
		t.Fatal(err)
	}
	h.rules[1].Destination = h.rules[0].Destination + "/nested"
	if _, err = parsePool(m, h.rules); err == nil {
		t.Fatal("nested destination allowed")
	}
}
