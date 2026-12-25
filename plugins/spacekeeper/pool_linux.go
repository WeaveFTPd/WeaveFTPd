package spacekeeper

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/sys/unix"
	"weaveftpd/internal/plugin"
)

func inspectDisk(root string) (poolDisk, uint64, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return poolDisk{}, 0, fmt.Errorf("missing or redirected root %s", root)
	}
	var st unix.Stat_t
	if err := unix.Stat(root, &st); err != nil {
		return poolDisk{}, 0, err
	}
	var stats unix.Statfs_t
	if err := unix.Statfs(root, &stats); err != nil {
		return poolDisk{}, 0, err
	}
	return poolDisk{root, int64(stats.Bavail) * int64(stats.Bsize), int64(stats.Blocks) * int64(stats.Bsize)}, uint64(st.Dev), nil
}

func (p *archivePool) disk(root string) (poolDisk, uint64, error) {
	if p.readDisk != nil {
		return p.readDisk(root)
	}
	return inspectDisk(root)
}

func (p *archivePool) mounts(s plugin.SlaveState) (int64, []poolDisk, error) {
	roots := map[string]string{}
	for _, r := range s.Roots {
		roots[r.Path] = cleanAbs(r.MountPath)
	}
	if roots[p.source] != p.sourceMount {
		return 0, nil, fmt.Errorf("source not reported on slave %s", s.Name)
	}
	src, dev, err := p.disk(p.source)
	if err != nil {
		return 0, nil, err
	}
	seen := map[uint64]bool{dev: true}
	var disks []poolDisk
	for _, root := range p.disks {
		d, id, err := p.disk(root)
		if err != nil {
			return 0, nil, err
		}
		var parent unix.Stat_t
		if roots[root] != p.mount || seen[id] || unix.Stat(path.Dir(root), &parent) != nil || uint64(parent.Dev) == id {
			return 0, nil, fmt.Errorf("unmounted, duplicate or unmatched disk %s", root)
		}
		seen[id] = true
		// Still check this mount for conflicts, but don't reclaim again until retry.
		if time.Now().Before(p.deferred[root]) {
			d.free, d.total = 0, 0
		}
		disks = append(disks, d)
	}
	return src.free, disks, nil
}

// Comparison input only. Read one short snapshot and close it before any
// filesystem calls so a remote mount cannot keep a database transaction open.
func inventory(file string, archive bool) ([]poolItem, error) {
	uri := url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro&_query_only=1&_busy_timeout=1000"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	q := "SELECT full_path,mtime,first_seen_at FROM incoming_releases WHERE deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM archive_copy_jobs WHERE source=full_path)"
	if archive {
		q = `SELECT full_path,mtime,0 FROM (
 SELECT full_path,mtime FROM archive_releases WHERE deleted_at IS NULL UNION ALL
 SELECT full_path,mtime FROM offsite_archive_releases WHERE deleted_at IS NULL)
 WHERE mtime>0 AND NOT EXISTS (SELECT 1 FROM archive_copy_jobs WHERE destination=full_path) ORDER BY mtime,full_path`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []poolItem
	for rows.Next() {
		var v poolItem
		if err := rows.Scan(&v.file, &v.modified, &v.seen); err != nil {
			return nil, err
		}
		if path.IsAbs(v.file) && path.Clean(v.file) == v.file && v.modified > 0 {
			items = append(items, v)
		}
	}
	return items, rows.Err()
}

// Without a comparison inventory use the configured section depths on disk.
func (p *archivePool) list(rules []rule, archive bool) ([]poolItem, error) {
	if p.index != "" {
		return inventory(p.index, archive)
	}
	var db *sql.DB
	if p.cacheDB != "" {
		var err error
		db, err = openSectionCache(p.cacheDB)
		if err != nil {
			return nil, err
		}
		defer db.Close()
	}
	var items []poolItem
	if p.cache == nil {
		p.cache = map[string]cachedSection{}
	}
	clock := time.Now()
	for key, c := range p.cache {
		if !clock.Before(c.until) {
			delete(p.cache, key)
		}
	}
	var visit func(string, bool) error
	visit = func(dir string, dated bool) error {
		real, err := filepath.EvalSymlinks(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || real != dir {
			return fmt.Errorf("unavailable section %s", dir)
		}
		// Cache only immediate archive release names and timestamps, never
		// payload manifests. Every selected victim is inspected again.
		var stamp int64
		if !dated && (archive || db != nil) {
			st, err := os.Stat(dir)
			if err != nil {
				return err
			}
			stamp = st.ModTime().UnixNano()
			if c, ok := p.cache[dir]; ok && c.stamp == stamp {
				items = append(items, c.entries...)
				return nil
			}
			if db != nil {
				c, ok, err := readSection(db, dir, stamp, clock)
				if err != nil {
					return err
				}
				if ok {
					p.cache[dir] = c
					items = append(items, c.entries...)
					return nil
				}
			}
		}
		start := len(items)
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		// Preserve filesystem discovery order rather than alphabetical names.
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			full := path.Join(dir, e.Name())
			if dated {
				if isDateBucketName(e.Name()) {
					if err := visit(full, false); err != nil {
						return err
					}
				}
				continue
			}
			st, err := e.Info()
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			v := poolItem{file: full, modified: st.ModTime().UnixMilli(), inode: st.Sys().(*syscall.Stat_t).Ino}
			if !archive && db != nil {
				v.seen = time.Now().UnixMilli()
			}
			items = append(items, v)
		}
		if !dated && (archive || db != nil) {
			ttl := 10 * time.Minute
			if !archive {
				ttl = time.Minute
			}
			c := cachedSection{stamp, clock.Add(ttl), append([]poolItem(nil), items[start:]...)}
			if db != nil {
				if err := writeSection(db, dir, c); err != nil {
					return err
				}
			}
			p.cache[dir] = c
		}
		return nil
	}
	for _, r := range rules {
		if archive {
			for _, root := range p.disks {
				if err := visit(path.Join(root, strings.TrimPrefix(r.Destination, p.mount)), r.DestinationDated); err != nil {
					return nil, err
				}
			}
		} else if err := visit(path.Join(p.source, strings.TrimPrefix(literalPrefix(r.Paths[0]), p.sourceMount)), r.DestinationDated); err != nil {
			return nil, err
		}
	}
	if !archive && db != nil {
		if err := trackIncoming(db, items); err != nil {
			return nil, err
		}
		if p.orderSamples > 0 {
			order := make(map[string]orderTime, len(items))
			for i, v := range items {
				c, ok := p.orderCache[v.file]
				if !ok || c.inode != v.inode || c.modified != v.modified {
					c = orderTime{v.inode, v.modified, sampledTime(v, p.orderSamples)}
				}
				order[v.file] = c
				items[i].modified = c.oldest
			}
			p.orderCache = order
		}
	}
	if archive {
		if p.orderSamples > 0 {
			if err := archiveOrder(db, items, p.orderSamples); err != nil {
				return nil, err
			}
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].archiveTime != items[j].archiveTime {
				return items[i].archiveTime < items[j].archiveTime
			}
			if p.orderSamples > 0 {
				return items[i].file < items[j].file
			}
			if items[i].modified == items[j].modified {
				return items[i].file < items[j].file
			}
			return items[i].modified < items[j].modified
		})
	}
	return items, nil
}

func openPaths() ([]string, error) {
	var files []string
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	for _, pid := range dirs {
		if !isDigits(pid.Name()) {
			continue
		}
		dir := path.Join("/proc", pid.Name(), "fd")
		fds, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, fd := range fds {
			name, err := os.Readlink(path.Join(dir, fd.Name()))
			if err == nil && path.IsAbs(name) {
				files = append(files, name)
			}
		}
	}
	return files, nil
}

func measureTree(dir string, cutoff time.Time) int64 {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return 0
	}
	var size int64
	err = filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if name == dir && !d.IsDir() {
			return fs.ErrInvalid
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		ct := st.Sys().(*syscall.Stat_t).Ctim
		if !cutoff.IsZero() && (st.ModTime().After(cutoff) || time.Unix(int64(ct.Sec), int64(ct.Nsec)).After(cutoff)) {
			return fs.ErrInvalid
		}
		if st.Mode().IsRegular() {
			size += st.Size()
		} else if !st.IsDir() {
			return fs.ErrInvalid
		}
		return nil
	})
	if err != nil {
		return 0
	}
	return size
}

func (p *archivePool) sources(h *Handler, items []poolItem, now time.Time, active, open []string, turbo bool) iter.Seq[poolItem] {
	groups := map[string]map[string]bool{}
	oldest := map[string]int64{}
	var ready []poolItem
	for _, v := range items {
		if !strings.HasPrefix(v.file, p.source+"/") {
			continue
		}
		src := path.Join(p.sourceMount, strings.TrimPrefix(v.file, p.source))
		name := path.Base(src)
		for _, r := range h.rules {
			match, _ := path.Match(r.Paths[0], src)
			if !match || strings.EqualFold(name, r.Name) || strings.HasPrefix(name, ".") || isDateBucketName(name) {
				continue
			}
			dest := r.Destination
			if r.DestinationDated {
				date := path.Base(path.Dir(src))
				if !isDateBucketName(date) {
					break
				}
				if groups[r.Destination] == nil {
					groups[r.Destination] = map[string]bool{}
				}
				groups[r.Destination][date] = true
				dest = path.Join(dest, date)
				if first, ok := oldest[dest]; !ok || v.modified < first {
					oldest[dest] = v.modified
				}
			}
			v.destination = path.Join(dest, name)
			cutoff := now.Add(-r.MinAge)
			if now.Before(p.deferred[v.file]) || max(v.seen, v.modified) > cutoff.UnixMilli() || hasActiveTransferUnder(src, active) || hasActiveTransferUnder(v.file, open) {
				break
			}
			v.cutoff = cutoff
			v.checkRace = r.SkipIncomplete
			ready = append(ready, v)
			break
		}
	}
	for i, v := range ready {
		ready[i].dated = len(groups[path.Dir(path.Dir(v.destination))]) > 1
		ready[i].bucketTime = oldest[path.Dir(v.destination)]
	}
	p.order(ready, turbo)
	// Lazy walk: only stat release contents until a usable plan is found.
	return func(yield func(poolItem) bool) {
		primary := len(ready)
		for idx := 0; idx < len(ready); idx++ {
			v := ready[idx]
			select {
			case <-h.stopCh:
				return
			default:
			}
			if idx < primary {
				v.size = measureTree(v.file, v.cutoff)
				if v.size <= 0 {
					continue
				}
				if turbo && p.max > 0 && (v.size < p.min || v.size > p.max) {
					ready = append(ready, v)
					continue
				}
			}
			if v.checkRace {
				src := path.Join(p.sourceMount, strings.TrimPrefix(v.file, p.source))
				_, _, _, present, total := h.svc.Bridge.PluginGetVFSRaceStats(src)
				if present < total {
					continue
				}
			}
			if !yield(v) {
				return
			}
		}
	}
}

func eligibleArchiveDay(date, format string, now time.Time, protect int) bool {
	if protect < 2 {
		protect = 2
	}
	var layout string
	switch normalizeArchiveDateFormat(format) {
	case "MMDD":
		layout = "20060102"
		full := fmt.Sprintf("%04d%s", now.Year(), date)
		if full > now.Format(layout) {
			full = fmt.Sprintf("%04d%s", now.Year()-1, date)
		}
		date = full
	case "YYYYMMDD":
		layout = "20060102"
	case "YYYY-MM-DD":
		layout = "2006-01-02"
	default:
		return false
	}
	d, err := time.ParseInLocation(layout, date, now.Location())
	return err == nil && d.Format(layout) == date && date <= now.AddDate(0, 0, -protect).Format(layout)
}

func (p *archivePool) victims(rules []rule, items []poolItem, now time.Time, active, open []string) []poolItem {
	sections := map[string]rule{}
	for _, r := range rules {
		if r.DestinationDated && p.datedEviction == "disabled" {
			continue
		}
		sections[strings.TrimPrefix(r.Destination, p.mount)] = r
	}
	var result []poolItem
	days := make(map[string]*archiveDay)
	for _, v := range items {
		for i, root := range p.disks {
			if !strings.HasPrefix(v.file, root+"/") {
				continue
			}
			rel := strings.TrimPrefix(v.file, root)
			dir := path.Dir(rel)
			r, ok := sections[dir]
			if !ok {
				r, ok = sections[path.Dir(dir)]
				date := path.Base(dir)
				if !ok || !r.DestinationDated || !isDateBucketName(date) {
					break
				}
				protected := false
				for n := 0; n < p.protect; n++ {
					if formatArchiveDateDir(now.AddDate(0, 0, -n), r.DestinationDateFormat) == date {
						protected = true
						break
					}
				}
				if protected {
					break
				}
			} else if r.DestinationDated {
				break
			}
			name := path.Base(rel)
			if r.DestinationDated && p.datedEviction == "day" {
				virtual := path.Join(p.mount, dir)
				day := days[virtual]
				if day == nil {
					if !eligibleArchiveDay(path.Base(dir), r.DestinationDateFormat, now, p.protect) {
						break
					}
					day = &archiveDay{virtual: virtual, members: make(map[string]poolItem), parts: make(map[int]string)}
					days[virtual] = day
					result = append(result, poolItem{day: day, disk: i, file: path.Dir(v.file), modified: v.modified})
				}
				if _, duplicate := day.members[name]; duplicate || strings.HasPrefix(name, ".") || strings.EqualFold(name, r.Name) || isDateBucketName(name) || hasActiveTransferUnder(virtual, active) || hasActiveTransferUnder(path.Dir(v.file), open) {
					day.blocked = true
				}
				day.parts[i] = path.Dir(v.file)
				day.members[name] = v
				break
			}
			if strings.HasPrefix(name, ".") || strings.EqualFold(name, r.Name) || isDateBucketName(name) || hasActiveTransferUnder(path.Join(p.mount, rel), active) || hasActiveTransferUnder(v.file, open) {
				break
			}
			v.disk = i
			result = append(result, v)
			break
		}
	}
	return result
}

// Only the planner changes reservations. Workers report completion after
// verification, VFS update and source cleanup, including on failure.
type copyResult struct {
	disk int
	err  error
}

type poolCopies struct {
	active map[int]poolItem
	done   chan copyResult
}

func (c poolCopies) wait(p *archivePool) error {
	r := <-c.done
	v := c.active[r.disk]
	delete(c.active, r.disk)
	if r.err != nil {
		p.postpone(v.file, time.Now())
		return fmt.Errorf("deferred %s: %w", v.file, r.err)
	}
	return nil
}

func (c poolCopies) conflicts(v poolItem) bool {
	for _, other := range c.active {
		if overlap(other.file, v.file) || overlap(other.destination, v.destination) {
			return true
		}
	}
	return false
}

func (c poolCopies) available(disks []poolDisk, free, target int64) bool {
	for i, v := range c.active {
		disks[i].free = 0
		disks[i].total = 0 // Exclude this disk from eviction as well as direct placement.
		if v.size >= target-free {
			return false
		}
		free += v.size
	}
	return true
}

func (p *archivePool) compare(h *Handler, state plugin.SlaveState, now time.Time) (msg string, retErr error) {
	src, _, err := p.disk(p.source)
	if err != nil {
		return "", err
	}
	free := src.free
	info := fmt.Sprintf("free=%d disks=%d turbo=%t", free, len(p.disks), free < p.turbo)
	for f, until := range p.deferred {
		if !now.Before(until) {
			delete(p.deferred, f)
		}
	}
	if free >= h.rules[0].TargetFreeBytes {
		p.running = false
		p.lastPreview = ""
	}
	requests := p.dueRequests(h, now)
	regular := p.running || belowThreshold(h.rules[0], free)
	if !regular && len(requests) == 0 {
		if p.cacheDB != "" && !now.Before(p.nextDiscovery) {
			// Observe incoming folders while idle, without touching archive mounts.
			if _, err := p.list(h.rules, false); err != nil {
				return "", err
			}
			p.nextDiscovery = now.Add(time.Minute)
		}
		h.poolStatus(free, "\x0303IDLE\x0f")
		return info + " idle", nil
	}
	free, disks, err := p.mounts(state)
	if err != nil {
		return "", err
	}
	if free >= h.rules[0].TargetFreeBytes && len(requests) == 0 {
		p.running = false
		return "idle: target reached", nil
	}
	p.running = regular && free < h.rules[0].TargetFreeBytes
	var incoming []poolItem
	if p.running {
		incoming, err = p.list(h.rules, false)
		if err != nil {
			return "", err
		}
	}
	open, err := openPaths()
	if err != nil {
		return "", err
	}
	active := h.activeTransferPaths()
	jobs, err := p.unfinishedCopies()
	if err != nil {
		return "", err
	}
	// Protect even deferred or conflicting copies from release and day eviction.
	for dst := range jobs {
		active = append(active, dst)
	}
	for _, v := range requests {
		active = append(active, v.destination)
	}
	ready := func(yield func(poolItem) bool) {
		for _, v := range requests {
			dir := v.file
			if v.wrapper != "" {
				dir = v.wrapper
			}
			src := path.Join(p.sourceMount, strings.TrimPrefix(dir, p.source))
			if hasActiveTransferUnder(src, active) || hasActiveTransferUnder(dir, open) {
				continue
			}
			if v.size > 0 && !yield(v) {
				return
			}
		}
		if p.running {
			p.sources(h, incoming, now, active, open, free < p.turbo)(yield)
		}
	}
	var oldest []poolItem
	loaded := false
	completed := 0
	copies := poolCopies{active: make(map[int]poolItem), done: make(chan copyResult, 4)}
	defer func() {
		for len(copies.active) > 0 {
			if err := copies.wait(p); err != nil {
				retErr = errors.Join(retErr, err)
			}
		}
	}()
	sizes := make(map[string]int64)
	measure := func(v poolItem) int64 {
		if size, ok := sizes[v.file]; ok {
			return size
		}
		size := measureTree(v.file, time.Time{})
		sizes[v.file] = size
		return size
	}
next:
	for v := range ready {
		if !v.request && free >= v.target(h) {
			break
		}
		if copies.conflicts(v) {
			continue
		}
	retry:
		// In turbo, reclaim on idle disks even when a busy disk could fit
		// the next move. Its reported free space includes unwritten bytes.
		for len(copies.active) > 0 {
			_, anyFits := place(disks, v.size+p.reserve, nil, measure)
			room := copies.available(disks, free, v.target(h))
			_, fits := place(disks, v.size+p.reserve, nil, measure)
			waitForSpace := !fits && (!h.enableFreeSpace || (anyFits && free >= p.turbo))
			if len(copies.active) >= p.slots(free) || !room || waitForSpace || len(copies.done) > 0 {
				if err := copies.wait(p); err != nil {
					return "", err
				}
				free, disks, err = p.mounts(state)
				if err != nil {
					return "", err
				}
				if free >= v.target(h) {
					break next
				}
				continue
			}
			break
		}
		if job, found := jobs[v.destination]; found {
			done, e := p.recoverCopy(h, state, v, job)
			if e != nil {
				h.logf("pool recovery deferred %q: %v", v.destination, e)
				p.postpone(v.file, time.Now())
				continue
			}
			delete(jobs, v.destination)
			free, disks, err = p.mounts(state)
			if err != nil {
				return "", err
			}
			if done {
				h.logf("pool recovered verified archive %q", v.destination)
				completed++
				if completed >= p.batch || free >= v.target(h) {
					break
				}
				continue
			}
			h.logf("pool retrying interrupted archive %q", v.destination)
			if free >= v.target(h) {
				break
			}
		}
		rel := strings.TrimPrefix(v.destination, p.mount)
		fits, err := canPlace(disks, rel, v.size+p.reserve)
		if err != nil {
			return "", err
		}
		if !fits {
			continue
		}
		plan, ok := place(disks, v.size+p.reserve, nil, measure)
		if !ok {
			if !h.enableFreeSpace {
				continue
			}
			if !loaded {
				archive, err := p.list(h.rules, true)
				if err != nil {
					return "", err
				}
				holds, err := p.protectedRequests(now)
				if err != nil {
					return "", err
				}
				oldest = p.victims(h.rules, archive, now, append(active, holds...), open)
				for _, item := range oldest {
					if item.day != nil {
						for _, r := range h.rules {
							if r.DestinationDated && r.Destination == path.Dir(item.day.virtual) {
								src := path.Join(p.source, strings.TrimPrefix(literalPrefix(r.Paths[0]), p.sourceMount), path.Base(item.day.virtual))
								if entries, err := os.ReadDir(src); !os.IsNotExist(err) && (err != nil || len(entries) != 0) {
									item.day.blocked = true
								}
							}
						}
					}
				}
				loaded = true
			}
			free, disks, err = p.mounts(state)
			if err != nil {
				return "", err
			}
			if free >= v.target(h) {
				return "idle: target reached", nil
			}
			if !copies.available(disks, free, v.target(h)) {
				break
			}
			plan, ok = p.planEviction(disks, v.size+p.reserve, oldest, measure)
		}
		if !ok {
			// A temporary disk reservation must not defer an entire source queue.
			if len(copies.active) > 0 {
				if err := copies.wait(p); err != nil {
					return "", err
				}
				free, disks, err = p.mounts(state)
				if err != nil {
					return "", err
				}
				if free >= v.target(h) {
					break
				}
				goto retry
			}
			if len(plan.victims) == p.maxDeletes {
				h.logf("pool cannot fit %q within max_deletes_per_move=%d; no deletion", v.file, p.maxDeletes)
			} else {
				h.logf("pool cannot fit %q: insufficient eligible archive space (%d candidates)", v.file, len(plan.victims))
			}
			continue
		}
		latest, current, err := p.mounts(state)
		if err != nil {
			return "", err
		}
		if latest >= v.target(h) {
			h.poolStatus(latest, "\x0303IDLE\x0f")
			return fmt.Sprintf("idle free=%d", latest), nil
		}
		if measureTree(v.file, v.cutoff) != v.size {
			continue next
		}
		// Capacity may have changed during the archive scan.
		if len(copies.active) >= p.slots(latest) || !copies.available(current, latest, v.target(h)) {
			break
		}
		plan, ok = p.planEviction(current, v.size+p.reserve, oldest, measure)
		if !ok {
			continue
		}
		if p.execute {
			if h.dryRun {
				return "", fmt.Errorf("conflicting execution mode")
			}
			if err := p.executePlan(h, state, v, plan, copies); err != nil {
				p.postpone(v.file, time.Now())
				return "", fmt.Errorf("deferred %s: %w", v.file, err)
			}
			completed++
			if len(plan.victims) > 0 {
				// Reuse this batch's ordered list. Reclaim can stop early;
				// keep any unused candidates. evict revalidates each release.
				removed := make(map[string]bool)
				for _, item := range plan.victims {
					if _, err := os.Lstat(item.file); os.IsNotExist(err) {
						removed[item.file] = true
						if item.day != nil {
							item.day.blocked = true
						}
					}
				}
				oldest = slices.DeleteFunc(oldest, func(item poolItem) bool { return removed[item.file] })
				clear(sizes)
			}
			if completed >= p.batch {
				break
			}
			free, disks, err = p.mounts(state)
			if err != nil {
				return "", err
			}
			if free >= v.target(h) {
				break
			}
			continue
		}
		key := fmt.Sprintf("%s\x00%d:%d", v.file, plan.target, v.size)
		for _, victim := range plan.victims {
			key += "\x00" + victim.file
		}
		if key == p.lastPreview {
			return info + " unchanged plan", nil
		}
		p.lastPreview = key
		for _, victim := range plan.victims {
			h.logf("DRY-RUN pool would delete %q bytes=%d for %q", victim.file, victim.size, v.file)
		}
		h.poolDebugPlan(latest, v, plan)
		return fmt.Sprintf("%s would archive %s -> %s bytes=%d deletions=%d", info, v.file, path.Join(disks[plan.target].root, rel), v.size, len(plan.victims)), nil
	}
	if completed > 0 {
		return fmt.Sprintf("archived %d release(s)", completed), nil
	}
	p.lastPreview = ""
	h.poolStatus(free, "No eligible release")
	return info + " no eligible source", nil
}

func (p *archivePool) planEviction(disks []poolDisk, need int64, oldest []poolItem, measure func(poolItem) int64) (poolPlan, bool) {
	return placeLimited(disks, need, oldest, measure, p.maxDeletes)
}

func belowThreshold(r rule, free int64) bool {
	return free <= r.TriggerFreeBytes && free < r.TargetFreeBytes
}

func canPlace(disks []poolDisk, rel string, need int64) (bool, error) {
	fits := false
	for _, d := range disks {
		if _, err := os.Lstat(path.Join(d.root, rel)); err == nil {
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		fits = fits || d.total >= need
	}
	return fits, nil
}
