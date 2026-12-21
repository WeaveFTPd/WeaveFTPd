package spacekeeper

import (
	"database/sql"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
	"weaveftpd/internal/plugin"
)

func TestPlacement(t *testing.T) {
	ds := []poolDisk{{"a", 10, 90}, {"b", 12, 80}}
	rows := []poolItem{{file: "old", disk: 0, size: 8}, {file: "next", disk: 1, size: 9}, {file: "keep", disk: 0, size: 25}}
	size := func(v poolItem) int64 { return v.size }
	for _, tc := range []struct {
		need          int64
		target, count int
		ok            bool
	}{{10, 1, 0, true}, {18, 0, 1, true}, {20, 1, 2, true}, {22, 0, 3, true}, {100, 0, 0, false}} {
		plan, ok := place(ds, tc.need, rows, size)
		if ok != tc.ok || plan.target != tc.target || len(plan.victims) != tc.count || ds[0].free != 10 {
			t.Fatal(tc, plan)
		}
	}
}

func TestIndependentCache(t *testing.T) {
	base := t.TempDir()
	p := archivePool{source: base + "/in", sourceMount: "/", cacheDB: base + "/cache.sqlite"}
	dir := p.source + "/books"
	rules := []rule{{Paths: []string{"/books/*"}}}
	if err := os.MkdirAll(dir+"/first", 0755); err != nil {
		t.Fatal(err)
	}
	items, err := p.list(rules, false)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	until := p.cache[dir].until
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE spacekeeper_incoming SET first_seen_ms=1234"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	p.cache = nil
	got, err := p.list(rules, false)
	if err != nil || !p.cache[dir].until.Equal(until) || len(got) != 1 || got[0].file != items[0].file || got[0].seen != 1234 {
		t.Fatal("cache not reused", got, err)
	}
	if err := os.Rename(dir+"/first", dir+"/second"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Hour)
	if err := os.Chtimes(dir, now, now); err != nil {
		t.Fatal(err)
	}
	got, err = p.list(rules, false)
	if err != nil || len(got) != 1 || got[0].file != dir+"/second" || got[0].seen <= 1234 {
		t.Fatal("stale entry", got, err)
	}
	if err := os.Remove(p.cacheDB); err != nil {
		t.Fatal(err)
	}
	p.cache = nil
	got, err = p.list(rules, false)
	if err != nil || len(got) != 1 || got[0].file != dir+"/second" {
		t.Fatal("rebuild", got, err)
	}
}

func TestOrderedBatches(t *testing.T) {
	p := archivePool{}
	items := []poolItem{
		{file: "/music/1217/b", modified: 40, dated: true, bucketTime: 10},
		{file: "/tv/first", modified: 50, seen: 1},
		{file: "/audio/1217/c", modified: 20, dated: true, bucketTime: 20},
		{file: "/tv/second", modified: 5, seen: 2},
		{file: "/music/1217/a", modified: 10, dated: true, bucketTime: 10},
	}
	p.order(items, false)
	for i, want := range []string{"a", "b", "c", "first", "second"} {
		if path.Base(items[i].file) != want {
			t.Fatal(items)
		}
	}
}

func TestArchiveOrderKeepsPhysicalTimestamp(t *testing.T) {
	dir := t.TempDir()
	p := archivePool{disks: []string{dir + "/disk"}, mount: "/vault", cacheDB: dir + "/order.sqlite", orderSamples: 51}
	rules := []rule{{Destination: "/vault/books"}}
	now := time.Now().Truncate(time.Second)
	for i, name := range []string{"a", "b"} {
		d := dir + "/disk/books/" + name
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d+"/part", []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(d+"/part", now, now.Add(-time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(d, now, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		items, err := p.list(rules, true)
		if err != nil || len(items) != 2 || path.Base(items[0].file) != "b" || items[0].modified != now.Add(time.Minute).UnixMilli() {
			t.Fatal(items, err)
		}
		p.cache = nil
	}
}

func TestOrderDoesNotBypassRecentUpload(t *testing.T) {
	base := t.TempDir()
	p := archivePool{source: base + "/in", sourceMount: "/", cacheDB: base + "/cache.sqlite", orderSamples: 51}
	dir := p.source + "/books/title"
	h := New()
	h.rules = []rule{{Paths: []string{"/books/*"}, Destination: "/cold/books", MinAge: time.Hour}}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/payload", []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-4 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(dir+"/payload", old, old); err != nil {
		t.Fatal(err)
	}
	items, err := p.list(h.rules, false)
	if err != nil || len(items) != 1 || items[0].modified != old.UnixMilli() {
		t.Fatal(items, err)
	}
	items[0].seen = old.UnixMilli()
	if len(slices.Collect(p.sources(h, items, time.Now(), nil, nil, false))) != 0 {
		t.Fatal("recent ctime bypassed")
	}
}

func TestReplanCapacity(t *testing.T) {
	p := archivePool{maxDeletes: 100}
	disks := []poolDisk{{"d1", 10, 100}, {"d2", 12, 100}}
	old := []poolItem{{file: "a", disk: 0, size: 5}, {file: "b", disk: 1, size: 9}}
	measure := func(v poolItem) int64 { return v.size }
	for _, tc := range []struct {
		free        int64
		disk, count int
	}{{10, 1, 2}, {16, 0, 1}, {22, 0, 0}} {
		disks[0].free = tc.free
		got, ok := p.planEviction(disks, 20, old, measure)
		if !ok || got.target != tc.disk || len(got.victims) != tc.count {
			t.Fatal(tc, got)
		}
	}
}

func TestPoolLargePlan(t *testing.T) {
	r := rule{Paths: []string{"/books/*"}, Destination: "/cold/books", Action: "archive_oldest", WatchMountPath: "/", MinAge: time.Hour, SkipActiveRaces: true}
	for _, limit := range []int{0, 20, 41, 100} {
		p, err := parsePool(map[string]any{"source_root": "/incoming", "mount_path": "/cold", "roots": []any{"/archive"}, "reserve_gb": 1, "max_deletes_per_move": limit}, []rule{r})
		if err != nil {
			t.Fatal(err)
		}
		plan, ok := p.planEviction([]poolDisk{{"disk", 1, 100}}, 42, make([]poolItem, 80), func(poolItem) int64 { return 1 })
		if ok != (limit >= 41) || ok && len(plan.victims) != 41 {
			t.Fatal(limit, ok, len(plan.victims))
		}
	}
}

func TestPoolPreview(t *testing.T) {
	root := t.TempDir()
	src := path.Join(root, "input")
	a := path.Join(root, "a")
	b := path.Join(root, "b")
	write := func(dir string, n int) string {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path.Join(dir, "file"), make([]byte, n), 0644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	now := time.Now().Add(2 * time.Hour)
	p := &archivePool{source: src, mount: "/vault", disks: []string{a, b}, min: 5, max: 10, protect: 2}
	const limit = 750 << 30
	r := rule{Paths: []string{"/x/*"}, Destination: "/vault/x", Name: "x", MinAge: time.Hour, TargetFreeBytes: limit, TriggerFreeBytes: limit - 1, Action: "archive_oldest", WatchMountPath: "/"}
	d := r
	d.Paths = []string{"/music/*/*"}
	d.Destination = "/vault/y"
	d.DestinationDated = true
	h := New()
	h.rules = []rule{r, d}
	if belowThreshold(r, limit) || !belowThreshold(r, limit-1) {
		t.Fatal("threshold")
	}
	big := write(src+"/x/big", 15)
	small := write(src+"/x/small", 6)
	busy := write(src+"/x/busy", 8)
	write(src+"/music/1010/old", 11)
	write(src+"/music/1011/new", 11)
	write(src+"/x/live", 7)
	entries, err := p.list(h.rules, false)
	if err != nil || len(entries) != 6 {
		t.Fatal(entries, err)
	}
	entries = append(entries, poolItem{file: src + "/x/gone"})
	pick := func(turbo bool, when time.Time) []poolItem {
		return slices.Collect(p.sources(h, entries, when, []string{"/x/live/file"}, []string{busy + "/file"}, turbo))
	}
	normal := pick(false, now)
	if len(normal) != 4 || !normal[0].dated || path.Dir(normal[0].destination) != "/vault/y/1010" {
		t.Fatal(normal)
	}
	if got := pick(true, now); len(got) != 4 || got[0].file != small {
		t.Fatal(got)
	}
	if len(pick(true, time.Now())) != 0 {
		t.Fatal("recent releases selected")
	}
	write(b+"/x/big", 3)
	if ok, err := canPlace([]poolDisk{{a, 20, 30}, {b, 20, 30}}, "/x/big", 15); err != nil || ok {
		t.Fatal("conflict", err)
	}
	write(a+"/y/"+now.Format("0102")+"/today", 4)
	write(b+"/y/"+now.AddDate(0, 0, -1).Format("0102")+"/yesterday", 4)
	archive, err := p.list(h.rules, true)
	if err != nil {
		t.Fatal(err)
	}
	if v := p.victims(h.rules, archive, now, nil, nil); len(v) != 1 || v[0].disk != 1 {
		t.Fatal(v)
	}
	if measureTree(big, now) != 15 || measureTree(b+"/x/big", now) != 3 {
		t.Fatal("mutated")
	}
	if _, _, err := p.mounts(plugin.SlaveState{Roots: []plugin.SlaveRootState{{Path: src, MountPath: "/"}, {Path: a, MountPath: p.mount}}}); err == nil {
		t.Fatal("ordinary directory counted as mounted disk")
	}
}

func TestPoolDebug(t *testing.T) {
	h := New()
	h.pool = &archivePool{disks: []string{"/pool/D1", "/pool/D2"}, mount: "/vault", turbo: 350 << 30}
	h.rules = []rule{{TargetFreeBytes: 750 << 30}}
	var lines []string
	h.svc = &plugin.Services{EmitEvent: func(kind, p, f, s string, n int64, speed float64, data map[string]string) {
		msg := data["message"]
		lines = append(lines, msg)
		if kind != "CUSTOM" || data["announce_type"] != "SPACEDEBUG" || !strings.Contains(msg, "DRY-RUN") || strings.ContainsAny(msg, "\r\n") || strings.Contains(msg, "/pool/") {
			t.Fatal(data)
		}
	}}
	item := poolItem{destination: "/vault/TV/Example", size: 13239370167}
	plan := poolPlan{target: 1, victims: []poolItem{{file: "/pool/D1/Audio/1210/Old\nFile", size: 500 << 20}, {file: "/pool/D2/TV/Other", disk: 1, size: 2 << 30}}}
	h.poolDebugPlan(788715556864, item, plan)
	if len(lines) != 0 {
		t.Fatal("debug off")
	}
	h.debug = true
	h.poolDebugPlan(788715556864, item, plan)
	if len(lines) != 4 {
		t.Fatal(lines)
	}
	for i, parts := range [][]string{{"734.5 GB", "750 GB", "Deletes: 2"}, {"\x0303ARCHIVE TO", "[D2]", "[TV] Example", "12.33 GB"}, {"\x0304DELETE FROM", "[D1]", "[Audio/1210] Old File", "500.0 MB"}, {"[D2]", "Other"}} {
		for _, part := range parts {
			if !strings.Contains(lines[i], part) {
				t.Fatal(i, part, lines[i])
			}
		}
	}
	h.poolDebugPlan(20<<30, item, poolPlan{})
	if len(lines) != 6 || !strings.Contains(lines[4], "TURBO") || !strings.Contains(lines[4], "Deletes: 0") {
		t.Fatal(lines)
	}
	if h.Init(nil, map[string]any{"archive_pool": map[string]any{}}) == nil {
		t.Fatal("pool allowed live actions")
	}
}

func TestInventory(t *testing.T) {
	f := path.Join(t.TempDir(), "index.sqlite")
	db, err := sql.Open("sqlite3", f)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE incoming_releases(full_path,mtime,first_seen_at,deleted_at);
 CREATE TABLE archive_copy_jobs(source,destination);
 CREATE TABLE archive_releases(full_path,mtime,deleted_at);
 CREATE TABLE offsite_archive_releases(full_path,mtime,deleted_at);
 INSERT INTO incoming_releases VALUES('/a',2,1,NULL),('/b',3,2,NULL);
 INSERT INTO archive_copy_jobs VALUES('/a','/c');
 INSERT INTO archive_releases VALUES('/c',1,NULL),('/d',4,NULL),('/e',2,3);
 INSERT INTO offsite_archive_releases VALUES('/f',3,NULL);`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if v, err := inventory(f, false); err != nil || len(v) != 1 || v[0].file != "/b" {
		t.Fatal(v, err)
	}
	if v, err := inventory(f, true); err != nil || len(v) != 2 || v[0].file != "/f" {
		t.Fatal(v, err)
	}
}
