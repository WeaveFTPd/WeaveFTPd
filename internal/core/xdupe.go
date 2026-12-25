package core

import (
	"fmt"
	"os"
	"path"
	"strings"
)

func (s *Session) xdupeActive() bool {
	return s.Config != nil && s.Config.XdupeEnabled && s.XDupeMode > 0
}

func (c *Config) xdupeMatches(name string) bool {
	if len(c.XdupePatterns) == 0 {
		return true
	}
	name = strings.ToLower(name)
	for _, pattern := range c.XdupePatterns {
		if ok, _ := path.Match(strings.ToLower(pattern), name); ok {
			return true
		}
	}
	return false
}

func (c *Config) xdupeReady(dir, name string, size int64, pending bool) bool {
	if c.XdupeFileCheck == 0 {
		return true
	}
	return size > 0 && (c.XdupeFileCheck == 1 || (!pending && !uploadPathReserved(path.Join(dir, name))))
}

func (s *Session) masterXDupeNames(bridge MasterBridge, dir string) []string {
	if !s.xdupeActive() || bridge == nil {
		return nil
	}
	entries := bridge.ListDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir && s.Config.xdupeMatches(e.Name) && s.Config.xdupeReady(dir, e.Name, e.Size, e.UploadPending) {
			names = append(names, e.Name)
		}
	}
	return names
}

func (s *Session) localXDupeNames(localDir, dir string) []string {
	if !s.xdupeActive() {
		return nil
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !s.Config.xdupeMatches(e.Name()) {
			continue
		}
		if s.Config.XdupeFileCheck != 0 {
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() || !s.Config.xdupeReady(dir, e.Name(), info.Size(), false) {
				continue
			}
		}
		names = append(names, e.Name())
	}
	return names
}

func (s *Session) writeXDupeLines(fileName string, names []string) {
	if !s.xdupeActive() {
		return
	}
	// A fallback without metadata must not undo the size or live-upload filter.
	if s.Config.XdupeFileCheck != 0 || !s.Config.xdupeMatches(fileName) {
		fileName = ""
	}
	for _, line := range xdupeResponseLines(s.XDupeMode, duplicateResponseFileNames(names, fileName)) {
		fmt.Fprintf(s.Conn, "553-%s\r\n", line)
	}
}
