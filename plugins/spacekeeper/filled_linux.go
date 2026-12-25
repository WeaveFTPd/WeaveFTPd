package spacekeeper

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"weaveftpd/internal/timeutil"
)

// Require an actual fill record as well as a matching physical directory.
// Never infer a fill from a prefix alone, or repurpose request statistics.
func (p *archivePool) dueRequests(h *Handler, now time.Time) []poolItem {
	q := p.requests
	if q == nil {
		return nil
	}
	root := path.Join(p.source, strings.TrimPrefix(q.dir, p.sourceMount))
	if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
		return nil
	}
	open, fills := h.svc.Bridge.GetRequestData(q.dir)
	blocked := map[string]bool{}
	for _, o := range open {
		blocked[strings.ToLower(o.Release)] = true
	}
	latest := map[string]time.Time{}
	for _, f := range fills {
		key := strings.ToLower(f.Release)
		t, err := time.ParseInLocation("2006-01-02 15:04", f.Date, timeutil.Location())
		if err != nil {
			blocked[key] = true
			continue
		}
		if t.After(latest[key]) {
			latest[key] = t
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		h.logf("cannot list filled requests: %v", err)
		return nil
	}
	var due []poolItem
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), q.prefix)
		if !ok || !e.IsDir() || name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "\\\r\n") {
			continue
		}
		key := strings.ToLower(name)
		filled := latest[key]
		if blocked[key] || filled.IsZero() || now.Before(filled.Add(q.age)) {
			continue
		}
		wrapper := path.Join(root, e.Name())
		size := measureTree(wrapper, now.Add(-q.age))
		if size <= 0 {
			continue
		}
		file := wrapper
		nested := path.Join(wrapper, name)
		if st, err := os.Lstat(nested); err == nil && st.IsDir() {
			children, err := os.ReadDir(wrapper)
			if err != nil || len(children) != 1 {
				continue
			}
			file = nested
		} else if err != nil && !os.IsNotExist(err) {
			continue
		}
		if now.Before(p.deferred[file]) {
			continue
		}
		for _, route := range q.routes {
			if !route.match.MatchString(name) {
				continue
			}
			dest := path.Join(archiveDestinationDir(route.section, filled.Unix()), name)
			src := path.Join(p.sourceMount, strings.TrimPrefix(file, p.source))
			if !h.svc.Bridge.FileExists(src) || h.svc.Bridge.FileExists(dest) {
				break
			}
			if route.section.SkipIncomplete {
				_, _, _, present, total := h.svc.Bridge.PluginGetVFSRaceStats(src)
				if present < total {
					break
				}
			}
			v := poolItem{request: true, file: file, size: size, destination: dest, modified: filled.UnixMilli(), cutoff: now.Add(-q.age)}
			if file != wrapper {
				v.wrapper = wrapper
			}
			due = append(due, v)
			break
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].modified < due[j].modified })
	return due
}

// Old request payloads can predate every other archive candidate. Protect by
// arrival time without changing FTP dates or the oldest-first sorting order.
func (p *archivePool) holdRequest(destination string) error {
	if p.protect == 0 || p.cacheDB == "" {
		return nil
	}
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		return err
	}
	defer db.Close()
	until := time.Now().Add(time.Duration(p.protect) * 24 * time.Hour)
	_, err = db.Exec("INSERT OR REPLACE INTO spacekeeper_request_holds(destination,expires) VALUES(?,?)", destination, until.Unix())
	return err
}

func (p *archivePool) protectedRequests(now time.Time) ([]string, error) {
	if p.cacheDB == "" {
		return nil, nil
	}
	db, err := openSectionCache(p.cacheDB)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err = db.Exec("DELETE FROM spacekeeper_request_holds WHERE expires<=?", now.Unix()); err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT destination FROM spacekeeper_request_holds")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var dst string
		if err := rows.Scan(&dst); err != nil {
			return nil, err
		}
		paths = append(paths, dst)
	}
	return paths, rows.Err()
}
