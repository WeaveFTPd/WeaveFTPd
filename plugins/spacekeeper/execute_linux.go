package spacekeeper

import (
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"weaveftpd/internal/plugin"
)

// Anchor all file operations to the opened release. A changed entry, symlink,
// nested filesystem or shared inode must never expand the deletion scope.
type entryStamp struct {
	mode               fs.FileMode
	size, mtime, ctime int64
	inode              uint64
}
type manifest map[string]entryStamp

func snapshot(root *os.Root) (manifest, error) {
	out := manifest{}
	var dev uint64
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		sys := st.Sys().(*syscall.Stat_t)
		if name == "." {
			dev = uint64(sys.Dev)
		}
		if dev != uint64(sys.Dev) || (!st.IsDir() && (!st.Mode().IsRegular() || sys.Nlink != 1)) {
			return fmt.Errorf("unsafe entry %q", name)
		}
		out[name] = entryStamp{st.Mode(), st.Size(), st.ModTime().UnixNano(), sys.Ctim.Nano(), sys.Ino}
		return nil
	})
	return out, err
}

func (m manifest) bytes() int64 {
	var total int64
	for _, st := range m {
		if st.mode.IsRegular() {
			total += st.size
		}
	}
	return total
}

func (m manifest) unchanged(root *os.Root) error {
	visible, err := os.Lstat(root.Name())
	if err != nil {
		return err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(opened, visible) {
		return fmt.Errorf("source directory replaced")
	}
	current, err := snapshot(root)
	if err != nil {
		return err
	}
	if !maps.Equal(m, current) {
		return fmt.Errorf("release changed during operation")
	}
	return nil
}

func (m manifest) verify(root *os.Root) error {
	got, err := snapshot(root)
	if err != nil {
		return err
	}
	if len(got) != len(m) {
		return fmt.Errorf("entry count mismatch")
	}
	for name, want := range m {
		v, ok := got[name]
		if !ok || v.mode.Type() != want.mode.Type() || (!v.mode.IsDir() && v.size != want.size) {
			return fmt.Errorf("name or size mismatch: %q", name)
		}
	}
	return nil
}

// A single background stream shares one buffer and pacing clock across
// files. Only the archive worker sleeps; FTP sessions never take this lock.
type copyPacer struct {
	h            *Handler
	buf          []byte
	next, sample time.Time
	rate         int
}

func (c *copyPacer) copy(out io.Writer, in io.Reader) (int64, error) {
	var written int64
	for {
		now := time.Now()
		if !now.Before(c.sample) {
			p := c.h.pool
			c.rate = p.copyRate
			if p.busyRate != p.copyRate && len(c.h.activeTransferPaths()) > 0 {
				c.rate = p.busyRate
			}
			c.sample = now.Add(2 * time.Second)
		}
		if c.next.Before(now) {
			c.next = now
		}
		n, err := in.Read(c.buf)
		if n > 0 {
			k, e := out.Write(c.buf[:n])
			written += int64(k)
			if e != nil {
				return written, e
			}
			if k != n {
				return written, io.ErrShortWrite
			}
			if c.rate > 0 {
				c.next = c.next.Add(time.Duration(n) * time.Second / time.Duration(c.rate<<20))
				time.Sleep(time.Until(c.next))
			}
		}
		if err == io.EOF {
			return written, nil
		}
		if err != nil {
			return written, err
		}
	}
}

func (c *copyPacer) copyEntry(src, dst *os.Root, name string, st entryStamp) error {
	if st.mode.IsDir() {
		return dst.Mkdir(name, 0755)
	}
	in, err := src.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || opened.Sys().(*syscall.Stat_t).Ino != st.inode {
		return fmt.Errorf("source replaced: %q", name)
	}
	out, err := dst.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, st.mode.Perm()&0666)
	if err != nil {
		return err
	}
	n, err := c.copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != st.size {
		return io.ErrShortWrite
	}
	stamp := time.Unix(0, st.mtime)
	return dst.Chtimes(name, stamp, stamp)
}

func (m manifest) copyTo(h *Handler, from, to *os.Root) error {
	c := copyPacer{h: h, buf: make([]byte, 1<<20)}
	for _, name := range slices.Sorted(maps.Keys(m)) {
		if name == "." {
			continue
		}
		if err := c.copyEntry(from, to, name, m[name]); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	}
	return m.verify(to)
}

// Never use recursive removal: any new file prevents removing its parent.
func (m manifest) remove(root *os.Root) error {
	if err := m.unchanged(root); err != nil {
		return err
	}
	keys := slices.Sorted(maps.Keys(m))
	for i := len(keys) - 1; i >= 0; i-- {
		name := keys[i]
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		sys := st.Sys().(*syscall.Stat_t)
		if sys.Ino != m[name].inode || (!st.IsDir() && sys.Ctim.Nano() != m[name].ctime) {
			return fmt.Errorf("entry replaced: %s", name)
		}
		if name == "." {
			current, err := os.Lstat(root.Name())
			if err != nil {
				return err
			}
			if !os.SameFile(st, current) {
				return fmt.Errorf("directory replaced")
			}
			return os.Remove(root.Name())
		}
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

func openRelease(file string, size int64) (*os.Root, manifest, error) {
	real, err := filepath.EvalSymlinks(file)
	if err != nil || real != file {
		return nil, nil, fmt.Errorf("unsafe release path %s", file)
	}
	root, err := os.OpenRoot(file)
	if err != nil {
		return nil, nil, err
	}
	m, err := snapshot(root)
	if err != nil || size <= 0 || m.bytes() != size {
		root.Close()
		return nil, nil, fmt.Errorf("release unavailable or changed: %s (%v)", file, err)
	}
	return root, m, nil
}

func poolIdle(h *Handler, virtual, file string) error {
	open, err := openPaths()
	if err != nil {
		return err
	}
	// Our own os.Root descriptor points at the directory, not a transfer.
	if hasActiveTransferUnder(virtual, h.activeTransferPaths()) {
		return fmt.Errorf("active transfer: %s", virtual)
	}
	for _, name := range open {
		if strings.HasPrefix(name, file+"/") {
			return fmt.Errorf("open file: %s", virtual)
		}
	}
	return nil
}

func originalDate(file string, mtime int64) (time.Time, bool) {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, file, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &st) == nil && st.Mask&unix.STATX_BTIME != 0 && st.Btime.Sec > 0 {
		return time.Unix(st.Btime.Sec, int64(st.Btime.Nsec)), true
	}
	return time.UnixMilli(mtime), false
}

func (p *archivePool) announce(h *Handler, v poolItem, disk int, deleted bool, date string) {
	if h.svc.EmitEvent == nil {
		return
	}
	dest := v.destination
	if deleted {
		dest = path.Join(p.mount, strings.TrimPrefix(v.file, p.disks[disk]))
	}
	dir := path.Dir(dest)
	folder := ""
	if isDateBucketName(path.Base(dir)) {
		folder = path.Base(dir)
		dir = path.Dir(dir)
	}
	section := path.Base(dir)
	kind, label := "SPACEARCHIVE", "ARCHIVE-"
	if p.offsite[p.disks[disk]] {
		kind, label = "SPACEOFFSITE", "OFFSITE-"
	}
	if deleted {
		kind = "SPACEDELETE"
	}
	h.svc.EmitEvent("CUSTOM", dest, path.Base(dest), section, v.size, 0, map[string]string{
		"announce_type": kind, "template": kind, "destination_label": label + section, "orig_section": section,
		"relname": cleanDebugText(path.Base(dest)), "date_folder": folder, "ftp_date": date, "size_mb": fmt.Sprintf("%.1f", float64(v.size)/(1<<20)),
	})
}

// Inspect every physical fragment before unlinking anything. Never recursively
// remove a path or drop the shared VFS directory before all roots are clear.
func (p *archivePool) evictDay(h *Handler, bridge poolBridge, v poolItem) error {
	day := v.day
	if p.datedEviction != "day" || day.blocked || !h.enableFreeSpace || !isDateBucketName(path.Base(day.virtual)) || !h.svc.Bridge.FileExists(day.virtual) {
		return fmt.Errorf("day not eligible: %s", day.virtual)
	}
	var ruleOK bool
	for _, r := range h.rules {
		if !r.DestinationDated || r.Destination != path.Dir(day.virtual) {
			continue
		}
		ruleOK = true
		if !eligibleArchiveDay(path.Base(day.virtual), r.DestinationDateFormat, time.Now(), p.protect) {
			return fmt.Errorf("protected day: %s", day.virtual)
		}
		src := path.Join(p.source, strings.TrimPrefix(literalPrefix(r.Paths[0]), p.sourceMount), path.Base(day.virtual))
		if entries, err := os.ReadDir(src); !os.IsNotExist(err) && (err != nil || len(entries) != 0) {
			return fmt.Errorf("day still on source: %s", day.virtual)
		}
	}
	if !ruleOK {
		return fmt.Errorf("unconfigured day: %s", day.virtual)
	}
	roots := make([]*os.Root, len(p.disks))
	trees := make([]manifest, len(p.disks))
	var size int64
	count := 0
	for i, disk := range p.disks {
		dir := path.Join(disk, strings.TrimPrefix(day.virtual, p.mount))
		real, err := filepath.EvalSymlinks(dir)
		if os.IsNotExist(err) && day.parts[i] == "" {
			continue
		}
		if err != nil || real != dir || day.parts[i] != "" && day.parts[i] != dir {
			return fmt.Errorf("day path changed: %s", dir)
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		tree, err := snapshot(root)
		if err != nil {
			return err
		}
		for name, st := range tree {
			if name == "." || strings.Contains(name, "/") {
				continue
			}
			item, ok := day.members[name]
			if !ok || !st.mode.IsDir() || item.file != path.Join(dir, name) || st.mtime/1e6 != item.modified || item.inode != 0 && item.inode != st.inode {
				return fmt.Errorf("day contents changed: %s/%s", dir, name)
			}
			count++
		}
		size += tree.bytes()
		roots[i], trees[i] = root, tree
	}
	if count != len(day.members) || size <= 0 || size != v.size {
		return fmt.Errorf("day manifest mismatch: %s", day.virtual)
	}
	for i, root := range roots {
		if root != nil {
			if err := poolIdle(h, day.virtual, root.Name()); err != nil {
				return err
			}
			if err := trees[i].unchanged(root); err != nil {
				return err
			}
		}
	}
	for i, root := range roots {
		if root != nil {
			if err := trees[i].remove(root); err != nil {
				return err
			}
		}
	}
	for _, disk := range p.disks {
		if _, err := os.Lstat(path.Join(disk, strings.TrimPrefix(day.virtual, p.mount))); !os.IsNotExist(err) {
			return fmt.Errorf("day still present: %s", day.virtual)
		}
	}
	if err := bridge.VFSDeleteOnly(day.virtual); err != nil {
		return err
	}
	p.announce(h, v, v.disk, true, "~"+time.UnixMilli(v.modified).Format("02-01-2006 15:04:05"))
	h.logf("pool deleted day %q (%d releases, %d bytes)", day.virtual, count, size)
	return nil
}

func (p *archivePool) evict(h *Handler, bridge poolBridge, v poolItem) error {
	if v.day != nil {
		return p.evictDay(h, bridge, v)
	}
	rel := strings.TrimPrefix(v.file, p.disks[v.disk])
	virtual := path.Join(p.mount, rel)
	if (p.datedEviction == "disabled" || p.datedEviction == "day") && isDateBucketName(path.Base(path.Dir(virtual))) {
		return fmt.Errorf("dated release protected: %s", virtual)
	}
	if !h.enableFreeSpace || !h.svc.Bridge.FileExists(virtual) {
		return fmt.Errorf("eviction disabled or missing from VFS: %s", virtual)
	}
	for i, d := range p.disks {
		if i == v.disk {
			continue
		}
		if _, err := os.Lstat(path.Join(d, rel)); !os.IsNotExist(err) {
			return fmt.Errorf("ambiguous victim %s", virtual)
		}
	}
	if err := poolIdle(h, virtual, v.file); err != nil {
		return err
	}
	root, m, err := openRelease(v.file, v.size)
	if err != nil {
		return err
	}
	defer root.Close()
	if m["."].mtime/1e6 != v.modified {
		return fmt.Errorf("victim age changed: %s", virtual)
	}
	if err := m.remove(root); err != nil {
		return err
	}
	if err := bridge.VFSDeleteOnly(virtual); err != nil {
		return fmt.Errorf("VFS cleanup required for %s: %w", virtual, err)
	}
	p.announce(h, v, v.disk, true, "~"+time.UnixMilli(v.modified).Format("02-01-2006 15:04:05"))
	h.logf("pool deleted %q", v.file)
	return nil
}

// Check the nearest existing parent before freeing space for a move.
func checkDestination(disk, rel string) error {
	name := strings.TrimPrefix(rel, "/")
	if !fs.ValidPath(name) || name == "." {
		return fs.ErrInvalid
	}
	dir := path.Join(disk, path.Dir(name))
	for {
		st, err := os.Lstat(dir)
		if os.IsNotExist(err) && dir != disk {
			dir = path.Dir(dir)
			continue
		}
		if err != nil || !st.IsDir() {
			return fmt.Errorf("invalid destination parent %s", dir)
		}
		real, err := filepath.EvalSymlinks(dir)
		root, rootErr := os.Stat(disk)
		if err != nil || real != dir || rootErr != nil || root.Sys().(*syscall.Stat_t).Dev != st.Sys().(*syscall.Stat_t).Dev {
			return fmt.Errorf("redirected destination parent %s", dir)
		}
		return unix.Access(dir, unix.W_OK|unix.X_OK)
	}
}

func (p *archivePool) executePlan(h *Handler, state plugin.SlaveState, v poolItem, plan poolPlan, copies poolCopies) error {
	bridge, ok := h.svc.Bridge.(poolBridge)
	if !ok || h.dryRun || !p.execute || p.index != "" || !h.enableArchive || len(plan.victims) > p.maxDeletes {
		return fmt.Errorf("execution not authorized")
	}
	source := path.Join(p.sourceMount, strings.TrimPrefix(v.file, p.source))
	if !h.svc.Bridge.FileExists(source) || h.svc.Bridge.FileExists(v.destination) {
		return fmt.Errorf("missing source or conflicting destination in VFS")
	}
	if err := poolIdle(h, source, v.file); err != nil {
		return err
	}
	src, m, err := openRelease(v.file, v.size)
	if err != nil {
		return err
	}
	dispatched := false
	defer func() {
		if !dispatched {
			src.Close()
		}
	}()
	date, exact := originalDate(v.file, v.modified)
	need := v.size + p.reserve
	rel := strings.TrimPrefix(v.destination, p.mount)
	var slots int
	for i := 0; ; i++ {
		select {
		case <-h.stopCh:
			return fmt.Errorf("stopping")
		default:
		}
		state, ok = findSlaveState(h.svc.ListSlaveStates(), state.Name)
		if !ok || !state.Available || state.ReadOnly {
			return fmt.Errorf("slave unavailable")
		}
		free, disks, err := p.mounts(state)
		if err != nil {
			return err
		}
		if free >= v.target(h) {
			return fmt.Errorf("target reached")
		}
		slots = p.slots(free)
		if len(copies.active) >= slots || !copies.available(disks, free, v.target(h)) {
			return fmt.Errorf("pending copy covers target")
		}
		if fits, err := canPlace(disks, rel, need); err != nil || !fits {
			return fmt.Errorf("conflicting destination or insufficient capacity")
		}
		if err := m.unchanged(src); err != nil {
			return err
		}
		if err := poolIdle(h, source, v.file); err != nil {
			return err
		}
		if direct, ok := place(disks, need, nil, nil); ok {
			plan.target = direct.target
			if err := checkDestination(disks[plan.target].root, rel); err != nil {
				return err
			}
			break
		}
		if i >= len(plan.victims) {
			return fmt.Errorf("replan required; reserve not available")
		}
		if _, busy := copies.active[plan.victims[i].disk]; busy {
			return fmt.Errorf("replan required; eviction disk busy")
		}
		if err := checkDestination(disks[plan.target].root, rel); err != nil {
			return err
		}
		victim := plan.victims[i]
		if victim.day != nil {
			if overlap(victim.day.virtual, v.destination) {
				return fmt.Errorf("incoming day protected")
			}
			for disk, running := range copies.active {
				if victim.day.parts[disk] != "" || overlap(victim.day.virtual, running.destination) {
					return fmt.Errorf("day in use")
				}
			}
		}
		before := disks[victim.disk]
		if err := p.evict(h, bridge, victim); err != nil {
			return err
		}
		if err := waitReclaim(before, func() (poolDisk, error) { d, _, err := p.disk(before.root); return d, err }, time.Second); err != nil {
			p.postpone(before.root, time.Now())
			return err
		}
	}
	disk := p.disks[plan.target]
	move := func() error {
		if err := p.transfer(h, bridge, src, m, source, v, disk, date, state.Name); err != nil {
			return err
		}
		p.announceMove(h, v, plan.target, date, exact)
		h.logf("pool verified and archived %q -> %s (%d bytes)", v.file, disk, v.size)
		return nil
	}
	if slots < 2 {
		return move()
	}
	dispatched = true
	copies.active[plan.target] = v
	h.logf("pool starting %q -> %s (%d/%d slots reserved)", v.file, disk, len(copies.active), slots)
	go func() {
		err := move()
		src.Close()
		copies.done <- copyResult{disk: plan.target, err: err}
	}()
	return nil
}

func (p *archivePool) announceMove(h *Handler, v poolItem, disk int, date time.Time, exact bool) {
	stamp := date.Format("02-01-2006 15:04:05")
	if !exact {
		stamp = "~" + stamp
	}
	p.announce(h, v, disk, false, stamp)
}

func waitReclaim(before poolDisk, read func() (poolDisk, error), delay time.Duration) error {
	for i := 0; i < 6; i++ {
		d, err := read()
		if err != nil {
			return err
		}
		if d.free > before.free {
			return nil
		}
		time.Sleep(delay)
	}
	return fmt.Errorf("no space reclaimed on %s; stopping eviction", before.root)
}

func (p *archivePool) transfer(h *Handler, b poolBridge, src *os.Root, m manifest, source string, v poolItem, disk string, date time.Time, slave string) error {
	rel := strings.TrimPrefix(v.destination, p.mount+"/")
	if rel == v.destination || !fs.ValidPath(rel) || rel == "." {
		return fs.ErrInvalid
	}
	base, err := os.OpenRoot(disk)
	if err != nil {
		return err
	}
	defer base.Close()
	parent := path.Dir(rel)

	dir := ""
	for _, part := range strings.Split(parent, "/") {
		dir = path.Join(dir, part)
		if err := base.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
			return err
		}
		entry, err := base.Lstat(dir)
		if err != nil || !entry.IsDir() {
			return fmt.Errorf("unsafe destination parent %s", dir)
		}
	}
	if real, err := filepath.EvalSymlinks(path.Join(disk, parent)); err != nil || real != path.Join(disk, parent) {
		return fmt.Errorf("redirected destination")
	}
	if err := base.Mkdir(rel, 0755); err != nil {
		return err
	}
	dest, err := base.OpenRoot(rel)
	if err != nil {
		return err
	}
	defer dest.Close()
	if p.cacheDB != "" {
		if err := p.recordCopy(v, disk, m, dest); err != nil {
			// Nothing was copied. Never remove a non-empty or replaced directory.
			if current, e := base.Lstat(rel); e == nil {
				if opened, e := dest.Stat("."); e == nil && os.SameFile(opened, current) {
					_ = base.Remove(rel)
				}
			}
			return err
		}
	}
	if err := m.copyTo(h, src, dest); err != nil {
		return fmt.Errorf("source retained; inspect %s: %w", v.destination, err)
	}
	if err := base.Chtimes(rel, date, date); err != nil {
		return err
	}
	if err := m.unchanged(src); err != nil {
		return err
	}
	if err := poolIdle(h, source, v.file); err != nil {
		return err
	}
	if err := m.verify(dest); err != nil {
		return err
	}
	visible, err := base.Lstat(rel)
	if err != nil {
		return err
	}
	opened, err := dest.Stat(".")
	if err != nil || !os.SameFile(opened, visible) {
		return fmt.Errorf("destination replaced")
	}
	return p.commitCopy(b, source, v, slave, m, src)
}

func (p *archivePool) commitCopy(b poolBridge, source string, v poolItem, slave string, m manifest, src *os.Root) error {
	if v.request {
		if err := p.holdRequest(v.destination); err != nil {
			return fmt.Errorf("source retained; request hold: %w", err)
		}
	}
	if err := b.VFSMoveOnly(source, v.destination, slave); err != nil {
		return fmt.Errorf("source retained; VFS move: %w", err)
	}
	if err := p.forgetCopy(v); err != nil {
		return fmt.Errorf("archive verified, source retained: %w", err)
	}
	if err := m.remove(src); err != nil {
		return fmt.Errorf("archive verified, source cleanup incomplete: %w", err)
	}
	if v.wrapper != "" {
		// Remove only the original, now empty container. Never recurse here.
		if err := syscall.Rmdir(v.wrapper); err != nil {
			return fmt.Errorf("archived, wrapper retained: %w", err)
		}
		if err := b.VFSDeleteOnly(path.Dir(source)); err != nil {
			return fmt.Errorf("archived, wrapper VFS cleanup: %w", err)
		}
	}
	return nil
}
