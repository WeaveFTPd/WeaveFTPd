package core

import (
	"os"
	"path/filepath"
	"sync"
)

var groupCache struct {
	sync.Mutex
	path   string
	info   os.FileInfo
	groups map[string]int
}

func cloneGroups(groups map[string]int) map[string]int {
	copy := make(map[string]int, len(groups))
	for name, gid := range groups {
		copy[name] = gid
	}
	return copy
}

// Return private maps: callers edit group membership during SITE commands.
func LoadGroupFile(path string) map[string]int {
	full, err := filepath.Abs(path)
	if err != nil {
		return map[string]int{}
	}
	groupCache.Lock()
	defer groupCache.Unlock()
	info, err := os.Stat(full)
	if err != nil {
		groupCache.groups = nil
		return map[string]int{}
	}
	if groupCache.groups != nil && groupCache.path == full && os.SameFile(info, groupCache.info) && info.ModTime().Equal(groupCache.info.ModTime()) && info.Size() == groupCache.info.Size() {
		return cloneGroups(groupCache.groups)
	}
	groups, readErr := readGroupFile(full)
	if readErr != nil {
		return map[string]int{}
	}
	// Do not cache across an atomic replacement while reading.
	after, err := os.Stat(full)
	if err == nil && os.SameFile(info, after) && info.ModTime().Equal(after.ModTime()) && info.Size() == after.Size() {
		groupCache.path, groupCache.info, groupCache.groups = full, info, cloneGroups(groups)
	}
	return groups
}
