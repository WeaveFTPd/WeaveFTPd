package spacekeeper

import (
	"bytes"
	"crypto/sha256"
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

	"weaveftpd/internal/plugin"
)

type interruptedCopy struct {
	source, disk, identity string
}

// Bind a journal entry to this directory and the original source snapshot.
// Normal moves hash metadata only; only recovery reads back file contents.
func copyIdentity(m manifest, dst *os.Root) (string, error) {
	info, err := dst.Stat(".")
	if err != nil {
		return "", err
	}
	st := info.Sys().(*syscall.Stat_t)
	digest := sha256.New()
	fmt.Fprintf(digest, "%d:%d\n", st.Dev, st.Ino)
	for _, name := range slices.Sorted(maps.Keys(m)) {
		fmt.Fprintf(digest, "%q:%v\n", name, m[name])
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func (p *archivePool) recordCopy(v poolItem, disk string, m manifest, dst *os.Root) error {
	id, err := copyIdentity(m, dst)
	if err != nil {
		return err
	}
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO spacekeeper_copies(destination,source,disk,identity) VALUES(?,?,?,?)", v.destination, v.file, disk, id)
	return err
}

func (p *archivePool) forgetCopy(v poolItem) error {
	if p.cacheDB == "" {
		return nil
	}
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("DELETE FROM spacekeeper_copies WHERE destination=? AND source=?", v.destination, v.file)
	return err
}

func (p *archivePool) unfinishedCopies() (map[string]interruptedCopy, error) {
	if p.cacheDB == "" || !p.execute {
		return nil, nil
	}
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query("SELECT destination,source,disk,identity FROM spacekeeper_copies")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]interruptedCopy)
	for rows.Next() {
		var dst string
		var job interruptedCopy
		if err := rows.Scan(&dst, &job.source, &job.disk, &job.identity); err != nil {
			return nil, err
		}
		out[dst] = job
	}
	return out, rows.Err()
}

func matchPrefix(h *Handler, src, dst *os.Root, name string, size int64, a, b []byte) error {
	in, err := src.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.Open(name)
	if err != nil {
		return err
	}
	defer out.Close()
	for size > 0 {
		select {
		case <-h.stopCh:
			return fmt.Errorf("stopping")
		default:
		}
		n := min(size, int64(len(a)))
		if _, err := io.ReadFull(in, a[:n]); err != nil {
			return err
		}
		if _, err := io.ReadFull(out, b[:n]); err != nil {
			return err
		}
		if !bytes.Equal(a[:n], b[:n]) {
			return fmt.Errorf("different data in %q", name)
		}
		size -= n
	}
	// A crash can happen after the last write but before the original Sync.
	return out.Sync()
}

// Only called for a currently eligible source, before allocating space.
// true means the original copy was complete and has now been committed.
func (p *archivePool) recoverCopy(h *Handler, state plugin.SlaveState, v poolItem, job interruptedCopy) (bool, error) {
	b, ok := h.svc.Bridge.(poolBridge)
	rel := strings.TrimPrefix(v.destination, p.mount+"/")
	source := path.Join(p.sourceMount, strings.TrimPrefix(v.file, p.source))
	if !ok || !p.execute || h.dryRun || !h.enableArchive || p.index != "" || job.source != v.file ||
		!slices.Contains(p.disks, job.disk) || !fs.ValidPath(rel) || rel == "." || !h.svc.Bridge.FileExists(source) || h.svc.Bridge.FileExists(v.destination) {
		return false, fmt.Errorf("unauthorized recovery or changed source")
	}
	for _, disk := range p.disks {
		if disk == job.disk {
			continue
		}
		if _, e := os.Lstat(path.Join(disk, rel)); !os.IsNotExist(e) {
			return false, fmt.Errorf("ambiguous archive location")
		}
	}
	target := path.Join(job.disk, rel)
	if err := checkDestination(job.disk, rel); err != nil {
		return false, err
	}
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return false, p.forgetCopy(v)
	}
	if real, err := filepath.EvalSymlinks(target); err != nil || real != target {
		return false, fmt.Errorf("missing or redirected target")
	}
	src, m, err := openRelease(v.file, v.size)
	if err != nil {
		return false, err
	}
	defer src.Close()
	dst, err := os.OpenRoot(target)
	if err != nil {
		return false, err
	}
	defer dst.Close()
	if id, err := copyIdentity(m, dst); err != nil || id != job.identity {
		return false, fmt.Errorf("changed source or replaced destination")
	}
	if err := poolIdle(h, source, v.file); err != nil {
		return false, err
	}
	if err := poolIdle(h, v.destination, target); err != nil {
		return false, err
	}
	partial, err := snapshot(dst)
	if err != nil {
		return false, err
	}
	complete := len(m) == len(partial)
	a, buff := make([]byte, 256<<10), make([]byte, 256<<10)
	for name, got := range partial {
		want, found := m[name]
		if !found || want.mode.Type() != got.mode.Type() {
			return false, fmt.Errorf("unexpected entry %q", name)
		}
		if got.mode.IsDir() {
			continue
		}
		if got.size > want.size {
			return false, fmt.Errorf("oversized file %q", name)
		}
		complete = complete && got.size == want.size
		if err := matchPrefix(h, src, dst, name, got.size, a, buff); err != nil {
			return false, err
		}
	}
	current, ok := findSlaveState(h.svc.ListSlaveStates(), state.Name)
	if !ok || !current.Available || current.ReadOnly {
		return false, fmt.Errorf("slave unavailable")
	}
	free, _, err := p.mounts(current)
	if err != nil || free >= h.rules[0].TargetFreeBytes {
		return false, fmt.Errorf("mounts changed or target reached")
	}
	if err := poolIdle(h, source, v.file); err != nil {
		return false, err
	}
	if err := poolIdle(h, v.destination, target); err != nil {
		return false, err
	}
	if err := m.unchanged(src); err != nil {
		return false, err
	}
	if err := partial.unchanged(dst); err != nil {
		return false, err
	}
	if !h.svc.Bridge.FileExists(source) || h.svc.Bridge.FileExists(v.destination) {
		return false, fmt.Errorf("VFS conflict")
	}
	if complete {
		date, exact := originalDate(v.file, v.modified)
		if err := dst.Chtimes(".", date, date); err != nil {
			return false, err
		}
		if current, err := os.Lstat(target); err != nil || current.Sys().(*syscall.Stat_t).Ino != partial["."].inode {
			return false, fmt.Errorf("destination replaced")
		}
		if err := p.commitCopy(b, source, v, state.Name, m, src); err != nil {
			return false, err
		}
		p.announceMove(h, v, slices.Index(p.disks, job.disk), date, exact)
		return true, nil
	}
	if err := partial.remove(dst); err != nil {
		return false, err
	}
	return false, p.forgetCopy(v)
}
