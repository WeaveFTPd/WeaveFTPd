package master

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"weaveftpd/internal/core"
	"weaveftpd/internal/zipscript"
)

func (b *Bridge) SetReleaseCollections(cfg core.ReleaseCollectionsConfig) {
	b.collectionMu.Lock()
	defer b.collectionMu.Unlock()
	b.collections = cfg.WithDefaults()
}

func (b *Bridge) collectionRoots() map[string]bool {
	b.collectionMu.RLock()
	cfg := b.collections.WithDefaults()
	b.collectionMu.RUnlock()
	roots := make(map[string]bool)
	for _, entry := range []struct {
		config core.ReleaseCollectionConfig
		nuked  bool
	}{{cfg.Incomplete, false}, {cfg.Nuked, true}} {
		p := "/" + entry.config.Name
		// Never shadow a real directory or an existing master-owned link.
		if entry.config.Enabled && b.sm.GetVFS().GetFile(p) == nil && b.sm.GetVFS().GetFile(collectionTarget(entry.nuked)) == nil && p != collectionTarget(false) && p != collectionTarget(true) {
			roots[p] = entry.nuked
		}
	}
	return roots
}

func (b *Bridge) IsReleaseCollectionPath(p string) bool {
	p = cleanBridgePath(p)
	for root := range b.collectionPaths() {
		if p == root || strings.HasPrefix(p, root+"/") {
			return true
		}
	}
	return false
}

func collectionTarget(nuked bool) string {
	if nuked {
		return "/.weaveftpd-nuked-releases"
	}
	return "/.weaveftpd-incomplete-releases"
}

// Backing directories are addressable but not separately advertised in root LIST.
func (b *Bridge) collectionPaths() map[string]bool {
	roots := b.collectionRoots()
	paths := make(map[string]bool, len(roots)*2)
	for root, nuked := range roots {
		paths[root] = nuked
		paths[collectionTarget(nuked)] = nuked
	}
	return paths
}

var collectionStartup = time.Now().Unix()

type collectionTime struct {
	mu      sync.Mutex
	version uint64
	modTime int64
}

func (b *Bridge) collectionModTime(nuked bool) int64 {
	cache := &b.collectionTimes[0]
	if nuked {
		cache = &b.collectionTimes[1]
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	vfs := b.sm.GetVFS()
	vfs.mu.RLock()
	version := vfs.persistVersion
	vfs.mu.RUnlock()
	if cache.modTime == 0 || cache.version != version {
		_, latest := b.scanCollection(nuked, true)
		if latest <= 0 {
			latest = collectionStartup
		}
		cache.version, cache.modTime = version, latest
	}
	return cache.modTime
}

func (b *Bridge) collectionDirectory(root string) core.MasterFileEntry {
	e := core.MasterFileEntry{Name: path.Base(root), IsDir: true, Mode: 0555, Owner: "WeaveFTPd", Group: "WeaveFTPd"}
	if nuked, ok := b.collectionRoots()[cleanBridgePath(root)]; ok {
		e.ModTime = b.collectionModTime(nuked)
		e.IsSymlink = true
		e.LinkTarget = collectionTarget(nuked)
	} else if nuked, ok := b.collectionPaths()[cleanBridgePath(root)]; ok {
		e.ModTime = b.collectionModTime(nuked)
	}
	return e
}

// Enumerate directory snapshots only. Derived entries are never persisted or
// sent to slaves, so scans, deletes and renames cannot leave stored aliases.
func (vfs *VirtualFileSystem) collectionCandidates() []*VFSFile {
	vfs.mu.RLock()
	defer vfs.mu.RUnlock()
	var out []*VFSFile
	for p, f := range vfs.files {
		if f.IsDir && !f.IsSymlink && !vfs.isHiddenPathLocked(p) {
			out = append(out, f)
		}
	}
	return out
}

func releaseCollectionName(p string) string {
	// Escape delimiters so literal characters cannot mimic a nested path.
	escape := strings.NewReplacer("%", "%25", ">", "%3E", "[", "%5B", "]", "%5D")
	parent := escape.Replace(strings.Trim(path.Dir(p), "/"))
	if parent == "" {
		parent = "."
	} else {
		parent = strings.ReplaceAll(parent, "/", " > ")
	}
	return fmt.Sprintf("[%s] %s", parent, strings.TrimPrefix(path.Base(p), "[NUKED]-"))
}

func (b *Bridge) collectionEntries(nuked bool) []core.MasterFileEntry {
	entries, _ := b.scanCollection(nuked, false)
	return entries
}

// Root listings need only the newest matching directory, not every alias.
func (b *Bridge) scanCollection(nuked, datesOnly bool) ([]core.MasterFileEntry, int64) {
	var latest int64
	vfs := b.sm.GetVFS()
	var entries []core.MasterFileEntry
	var markers map[string]bool
	if !nuked {
		markers = b.incompleteMarkerTargets()
	}
	for _, f := range vfs.collectionCandidates() {
		if datesOnly && f.LastModified <= latest {
			continue
		}
		if nuked != strings.HasPrefix(path.Base(f.Path), "[NUKED]-") {
			continue
		}
		// Older snapshots can contain shadow children underneath a Today link.
		// Only canonical directories belong in a collection, never alias subtrees.
		if vfs.ResolvePath(f.Path) != f.Path {
			continue
		}
		if !nuked {
			status, ok := vfs.GetReleaseStatus(f.Path)
			if !ok || !(status.Total > 0 && status.Present < status.Total || markers[f.Path]) || zipscript.IsFixRelease(f.Path) {
				continue
			}
		}
		// Recheck existence after status evaluation; do not resurrect stale snapshots.
		current := vfs.GetFile(f.Path)
		if current == nil || !current.IsDir || current.IsSymlink {
			continue
		}
		if datesOnly {
			latest = max(latest, current.LastModified)
			continue
		}
		e := masterEntryFromVFSFile(current)
		e.Name = releaseCollectionName(f.Path)
		e.IsSymlink, e.CollectionLink = true, true
		e.LinkTarget = f.Path
		e.Mode = 0555
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, latest
}

func (b *Bridge) incompleteMarkerTargets() map[string]bool {
	vfs := b.sm.GetVFS()
	cfg := b.sm.statusMarkerConfig().Zipscript
	patterns := []string{zipscript.IncompleteIndicator(cfg, ""), zipscript.NoSFVIndicator(cfg), zipscript.NFOIndicator(cfg), zipscript.CDIndicator(cfg)}
	targets := make(map[string]bool)
	vfs.mu.RLock()
	var links []*VFSFile
	for _, f := range vfs.files {
		if f.IsSymlink && f.LinkTarget != "" && !vfs.isHiddenPathLocked(f.Path) {
			links = append(links, f)
		}
	}
	vfs.mu.RUnlock()
	for _, link := range links {
		target := link.LinkTarget
		if !strings.HasPrefix(target, "/") {
			target = path.Join(path.Dir(link.Path), target)
		}
		target = vfs.ResolvePath(target)
		status, ok := vfs.GetReleaseStatus(target)
		if !ok {
			continue
		}
		for i, pattern := range patterns {
			if pattern == "" || !zipscript.IsIncompleteMarkerName(pattern, path.Base(link.Path)) {
				continue
			}
			if i == 0 && status.Total > 0 && status.Present >= status.Total {
				continue
			}
			if i == 1 && status.HasSFV || i == 2 && status.HasNFO {
				continue
			}
			targets[target] = true
		}
	}
	return targets
}

func (b *Bridge) collectionListing(p string) ([]core.MasterFileEntry, bool) {
	p = cleanBridgePath(p)
	if nuked, ok := b.collectionPaths()[p]; ok {
		return b.collectionEntries(nuked), true
	}
	return nil, false
}

func (b *Bridge) resolveCollectionPath(p string) string {
	p = cleanBridgePath(p)
	for root, nuked := range b.collectionRoots() {
		target := collectionTarget(nuked)
		if p == root || p == target {
			// CWD/PWD retain the public name, even if a client follows the target.
			return root
		}
		prefix := root + "/"
		if strings.HasPrefix(p, target+"/") {
			prefix = target + "/"
		}
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		name, suffix, _ := strings.Cut(rest, "/")
		for _, entry := range b.collectionEntries(nuked) {
			if entry.Name == name {
				return path.Join(entry.LinkTarget, suffix)
			}
		}
	}
	return p
}
