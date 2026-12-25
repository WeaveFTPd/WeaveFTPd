package spacekeeper

import (
	"fmt"
	"path"
	"runtime"
	"sort"
	"strings"
	"time"

	"weaveftpd/internal/plugin"
)

// The handler loop owns planning, eviction and reservations, even with two copies.
type archivePool struct {
	requests                 *filledRequests
	source, mount, index     string
	cacheDB                  string
	disks                    []string
	reserve, turbo, min, max int64
	protect                  int
	datedEviction            string
	sourceMount              string
	offsite                  map[string]bool
	execute                  bool
	retry                    time.Duration
	deferred                 map[string]time.Time
	maxDeletes, batch        int
	parallel                 int
	turboParallel            int
	orderSamples             int
	orderCache               map[string]orderTime
	running                  bool
	lastPreview              string
	nextDiscovery            time.Time
	copyRate, busyRate       int
	cache                    map[string]cachedSection
	readDisk                 func(string) (poolDisk, uint64, error)
}

type poolBridge interface {
	VFSMoveOnly(from, to, slave string) error
	VFSDeleteOnly(file string) error
}

func (h *Handler) validatePool(cfg map[string]any) error {
	p := h.pool
	raw, _ := cfg["rules"].([]any)
	if len(h.rules) != len(raw) || runtime.GOOS != "linux" {
		return fmt.Errorf("archive_pool requires Linux and valid rules")
	}
	if cfg["dry_run"] == true && !p.execute {
		return nil
	}
	if cfg["dry_run"] != false || !p.execute || p.index != "" || cfg["enable_archive_actions"] != true {
		return fmt.Errorf("live pool requires dry_run: false, execute: true, enable_archive_actions: true and no comparison inventory")
	}
	if _, ok := cfg["enable_freespace_actions"].(bool); !ok {
		return fmt.Errorf("explicit enable_freespace_actions required")
	}
	if h.svc == nil || h.svc.ListActiveSessions == nil {
		return fmt.Errorf("live pool needs active sessions")
	}
	if _, ok := h.svc.Bridge.(poolBridge); !ok {
		return fmt.Errorf("live pool needs master VFS callbacks")
	}
	return nil
}

func (p *archivePool) postpone(file string, now time.Time) {
	if p.deferred == nil {
		p.deferred = map[string]time.Time{}
	}
	p.deferred[file] = now.Add(p.retry)
}

func parsePool(raw any, rules []rule) (*archivePool, error) {
	m, ok := raw.(map[string]any)
	if !ok || len(rules) == 0 {
		return nil, fmt.Errorf("archive_pool requires archive rules")
	}
	p := &archivePool{source: stringValue(m, "source_root", ""), mount: stringValue(m, "mount_path", ""), index: stringValue(m, "inventory_db", ""), disks: stringSliceConfig(m["roots"]), reserve: bytesFromRule(m, "reserve"), turbo: bytesFromRule(m, "turbo_below"), min: int64Value(m, "prefer_min_mb", 0) * 1000000, max: int64Value(m, "prefer_max_mb", 0) * 1000000, protect: intValue(m, "protect_days", 2)}
	if len(p.disks) == 0 || p.protect < 0 || p.protect > 366 || p.reserve <= 0 || p.min < 0 || p.max < p.min {
		return nil, fmt.Errorf("invalid archive_pool limits or roots")
	}
	seen := map[string]bool{}
	if p.index != "" && !path.IsAbs(p.index) {
		return nil, fmt.Errorf("inventory_db must be absolute")
	}
	for _, v := range append([]string{p.source, p.mount}, p.disks...) {
		if !path.IsAbs(v) || path.Clean(v) != v || v == "/" || seen[v] {
			return nil, fmt.Errorf("invalid or duplicate archive_pool path %q", v)
		}
		seen[v] = true
	}
	first := rules[0]
	p.cacheDB = stringValue(m, "cache_db", "")
	if p.cacheDB != "" {
		if p.index != "" || !path.IsAbs(p.cacheDB) || path.Clean(p.cacheDB) != p.cacheDB {
			return nil, fmt.Errorf("cache_db requires an absolute local path and no inventory_db")
		}
		for _, root := range append([]string{p.source}, p.disks...) {
			if overlap(root, p.cacheDB) {
				return nil, fmt.Errorf("cache_db must be outside FTP storage")
			}
		}
	}
	p.sourceMount = first.WatchMountPath
	p.retry = durationSecondsConfig(m, "retry_seconds", 1800)
	p.datedEviction = stringValue(m, "dated_eviction", "release")
	if p.datedEviction != "release" && p.datedEviction != "disabled" && p.datedEviction != "day" {
		return nil, fmt.Errorf("dated_eviction must be release, day or disabled")
	}
	p.batch = intValue(m, "batch_size", 1)
	p.parallel = intValue(m, "parallel_copies", 1)
	if p.parallel < 1 || p.parallel > 2 || p.parallel > len(p.disks) || p.parallel > p.batch {
		return nil, fmt.Errorf("parallel_copies must be 1 or 2 and cannot exceed batch_size or the number of roots")
	}
	p.turboParallel = intValue(m, "turbo_parallel_copies", p.parallel)
	if p.turboParallel < p.parallel || p.turboParallel > min(4, len(p.disks), p.batch) {
		return nil, fmt.Errorf("turbo_parallel_copies must be at least parallel_copies and cannot exceed 4, batch_size or the number of roots")
	}
	p.copyRate = intValue(m, "copy_mib_per_second", 150)
	p.busyRate = intValue(m, "busy_mib_per_second", p.copyRate)
	if p.copyRate < 0 || p.busyRate < 0 || p.copyRate > 1048576 || p.busyRate > 1048576 {
		return nil, fmt.Errorf("invalid pool copy rates")
	}
	p.maxDeletes = intValue(m, "max_deletes_per_move", 20)
	p.orderSamples = intValue(m, "order_sample_files", 0)
	if p.orderSamples < 0 || p.orderSamples > 256 || (p.orderSamples > 0 && p.cacheDB == "") {
		return nil, fmt.Errorf("order_sample_files must be 0..256 and requires cache_db when enabled")
	}
	p.execute = m["execute"] == true
	if p.retry <= 0 || p.batch < 1 || p.maxDeletes < 0 || p.sourceMount == "" || p.sourceMount == p.mount {
		return nil, fmt.Errorf("invalid pool retry, action limits or source mount")
	}
	p.offsite = map[string]bool{}
	for _, d := range stringSliceConfig(m["offsite_roots"]) {
		if !seen[d] || d == p.source || d == p.mount {
			return nil, fmt.Errorf("unknown offsite root %q", d)
		}
		p.offsite[d] = true
	}
	for _, d := range p.disks {
		if strings.HasPrefix(d, p.source+"/") || strings.HasPrefix(p.source, d+"/") {
			return nil, fmt.Errorf("nested source and disk: %s", d)
		}
	}
	var sources, dests []string
	for _, r := range rules {
		suffix := "/*"
		if r.DestinationDated {
			suffix = "/*/*"
		}
		if r.Action != "archive_oldest" || r.WatchMountPath != p.sourceMount || r.Slave != first.Slave || r.TriggerFreeBytes != first.TriggerFreeBytes || r.TargetFreeBytes != first.TargetFreeBytes || !strings.HasPrefix(r.Destination, p.mount+"/") || len(r.Paths) != 1 || !strings.HasSuffix(r.Paths[0], suffix) || strings.ContainsAny(strings.TrimSuffix(r.Paths[0], suffix), "*?[") || len(r.TargetSlaves) > 0 || r.MinAge <= 0 || !r.SkipActiveRaces {
			return nil, fmt.Errorf("incompatible archive_pool rule %q", r.Name)
		}
		src := literalPrefix(r.Paths[0])
		if src == p.sourceMount || !strings.HasPrefix(src, strings.TrimSuffix(p.sourceMount, "/")+"/") || overlap(src, p.mount) {
			return nil, fmt.Errorf("invalid archive source %q", src)
		}
		for i := range sources {
			if overlap(src, sources[i]) || overlap(r.Destination, dests[i]) {
				return nil, fmt.Errorf("overlapping archive sections: %s", r.Name)
			}
		}
		sources = append(sources, src)
		dests = append(dests, r.Destination)
	}
	if raw, ok := m["filled_requests"]; ok {
		var err error
		p.requests, err = p.parseRequests(raw, rules, sources)
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

func overlap(a, b string) bool {
	return strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/")
}

func (p *archivePool) slots(free int64) int {
	if free < p.turbo {
		return max(1, p.parallel, p.turboParallel)
	}
	return max(1, p.parallel)
}

type poolDisk struct {
	root        string
	free, total int64
}
type cachedSection struct {
	stamp   int64
	until   time.Time
	entries []poolItem
}
type orderTime struct {
	inode            uint64
	modified, oldest int64
}
type poolItem struct {
	request        bool
	wrapper        string
	archiveTime    int64
	inode          uint64
	bucketTime     int64
	checkRace      bool
	file           string
	modified, seen int64
	size           int64
	disk           int
	dated          bool
	destination    string
	cutoff         time.Time
	day            *archiveDay
}

type archiveDay struct {
	virtual string
	members map[string]poolItem
	parts   map[int]string
	blocked bool
}
type poolPlan struct {
	target  int
	victims []poolItem
}

// Input is ordered globally. Charge space only to the disk that owns each
// victim and stop immediately when one disk fits the incoming release.
func place(disks []poolDisk, need int64, oldest []poolItem, measure func(poolItem) int64) (poolPlan, bool) {
	plan, ok := placeLimited(disks, need, oldest, measure, len(oldest))
	if !ok {
		return poolPlan{}, false
	}
	return plan, true
}

func placeLimited(disks []poolDisk, need int64, oldest []poolItem, measure func(poolItem) int64, limit int) (poolPlan, bool) {
	plan := poolPlan{target: -1}
	free := make([]int64, len(disks))
	for i, d := range disks {
		free[i] = d.free
		if d.free >= need && (plan.target < 0 || d.free > free[plan.target]) {
			plan.target = i
		}
	}
	if plan.target >= 0 {
		return plan, true
	}
	for _, v := range oldest {
		if len(plan.victims) >= limit {
			break
		}
		if v.day != nil {
			// A day is one eviction. Its bytes are not interchangeable across disks.
			if v.day.blocked {
				continue
			}
			gains := make(map[int]int64)
			for i, dir := range v.day.parts {
				if disks[i].total == 0 {
					break
				}
				size := measure(poolItem{file: dir, disk: i})
				if size <= 0 {
					break
				}
				gains[i] = size
			}
			if len(gains) != len(v.day.parts) || len(gains) == 0 {
				continue
			}
			v.size = 0
			for i := range disks {
				if gains[i] == 0 {
					continue
				}
				free[i] += gains[i]
				v.size += gains[i]
				if free[i] > free[v.disk] {
					v.disk = i
				}
			}
			v.file = v.day.parts[v.disk]
			plan.victims = append(plan.victims, v)
			if free[v.disk] >= need {
				plan.target = v.disk
				return plan, true
			}
			continue
		}
		if disks[v.disk].total < need {
			continue
		}
		v.size = measure(v)
		if v.size <= 0 {
			continue
		}
		plan.victims = append(plan.victims, v)
		free[v.disk] += v.size
		if free[v.disk] >= need {
			plan.target = v.disk
			return plan, true
		}
	}
	return plan, false
}

func (p *archivePool) order(items []poolItem, turbo bool) {
	preferred := func(v poolItem) bool {
		if turbo {
			return v.size >= p.min && v.size <= p.max
		}
		return v.dated
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if preferred(a) != preferred(b) {
			return preferred(a)
		}
		if !turbo && a.dated {
			if a.bucketTime != b.bucketTime {
				return a.bucketTime < b.bucketTime
			}
			if x, y := path.Dir(a.file), path.Dir(b.file); x != y {
				return x < y
			}
		} else if a.seen != b.seen {
			return a.seen < b.seen
		}
		if a.modified != b.modified {
			return a.modified < b.modified
		}
		return a.file < b.file
	})
}

func (h *Handler) evaluatePool(states []plugin.SlaveState, now time.Time) {
	state, ok := findSlaveState(states, h.rules[0].Slave)
	if !ok || !state.Available || state.ReadOnly {
		return
	}
	msg, err := h.pool.compare(h, state, now)
	if err != nil {
		msg = "blocked: " + err.Error()
		h.poolDebug("\x0304BLOCKED\x0f " + cleanDebugText(err.Error()))
	}
	if h.dryRun {
		h.logf("DRY-RUN pool %s", msg)
	} else {
		h.logf("LIVE pool %s", msg)
	}
}

func cleanDebugText(msg string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, msg)
}

func (h *Handler) poolDebug(msg string) {
	if h.debug && h.svc.EmitEvent != nil {
		prefix := "\x02\x0310[SPACEKEEPER]\x0f \x0307DRY-RUN\x0f "
		if h.pool != nil && h.pool.execute {
			prefix = "\x02\x0310[SPACEKEEPER]\x0f LIVE "
		}
		h.svc.EmitEvent("CUSTOM", "/", "", "", 0, 0, map[string]string{"announce_type": "SPACEDEBUG", "message": prefix + msg})
	}
}

func (h *Handler) poolStatus(free int64, status string) {
	mode := "Normal"
	if free < h.pool.turbo {
		mode = "\x0304TURBO\x0f"
	}
	h.poolDebug(fmt.Sprintf("Free: \x0303%.1f GB\x0f | Target: %.0f GB | %d disks | %s | %s",
		float64(free)/(1<<30), float64(h.rules[0].TargetFreeBytes)/(1<<30), len(h.pool.disks), mode, status))
}

func (h *Handler) poolDebugPlan(free int64, incoming poolItem, plan poolPlan) {
	if !h.debug {
		return
	}
	h.poolStatus(free, fmt.Sprintf("Deletes: %d", len(plan.victims)))
	line := func(action string, disk int, item poolItem, relative string) {
		size := fmt.Sprintf("%.2f GB", float64(item.size)/(1<<30))
		if item.size < 1<<30 {
			size = fmt.Sprintf("%.1f MB", float64(item.size)/(1<<20))
		}
		h.poolDebug(fmt.Sprintf("%s\x0f \x0312[%s]\x0f [%s] %s | %s",
			action, cleanDebugText(path.Base(h.pool.disks[disk])),
			cleanDebugText(strings.Trim(path.Dir(relative), "/")), cleanDebugText(path.Base(relative)), size))
	}
	line("\x0303ARCHIVE TO", plan.target, incoming, strings.TrimPrefix(incoming.destination, h.pool.mount))
	for _, v := range plan.victims {
		line("\x0304DELETE FROM", v.disk, v, strings.TrimPrefix(v.file, h.pool.disks[v.disk]))
	}
}
