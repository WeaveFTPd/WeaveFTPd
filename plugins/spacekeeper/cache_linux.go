package spacekeeper

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Each section is one atomic snapshot. No SQL transaction spans filesystem I/O.
type cachedRelease struct {
	Name     []byte
	Modified int64
	Inode    uint64
}

// Keep discovery order independently of the short-lived directory cache.
// Only reconcile after a complete source scan, and never write per FTP event.
func trackIncoming(db *sql.DB, items []poolItem) error {
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS spacekeeper_incoming(path TEXT PRIMARY KEY, inode INTEGER NOT NULL, first_seen_ms INTEGER NOT NULL)"); err != nil {
		return err
	}
	rows, err := db.Query("SELECT path,inode,first_seen_ms FROM spacekeeper_incoming")
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]poolItem{}
	for rows.Next() {
		var v poolItem
		if err := rows.Scan(&v.file, &v.inode, &v.seen); err != nil {
			return err
		}
		known[v.file] = v
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var fresh []poolItem
	for i, v := range items {
		old, ok := known[v.file]
		delete(known, v.file)
		if ok && old.inode == v.inode && old.seen > 0 {
			items[i].seen = old.seen
		} else {
			if v.seen == 0 {
				items[i].seen = time.Now().UnixMilli()
			}
			fresh = append(fresh, items[i])
		}
	}
	if len(fresh)+len(known) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for file := range known {
		if _, err := tx.Exec("DELETE FROM spacekeeper_incoming WHERE path=?", file); err != nil {
			return err
		}
	}
	for _, v := range fresh {
		if _, err := tx.Exec("INSERT OR REPLACE INTO spacekeeper_incoming(path,inode,first_seen_ms) VALUES(?,?,?)", v.file, v.inode, v.seen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Persist the archive ordering key separately from the directory timestamp:
// deletion must still check the latter. Never hold a transaction over NFS.
func archiveOrder(db *sql.DB, items []poolItem, limit int) error {
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS spacekeeper_archive(path TEXT PRIMARY KEY, inode INTEGER, modified INTEGER, samples INTEGER, oldest INTEGER)"); err != nil {
		return err
	}
	rows, err := db.Query("SELECT path,inode,modified,oldest FROM spacekeeper_archive WHERE samples=?", limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	saved := make(map[string]orderTime, len(items))
	for rows.Next() {
		var file string
		var c orderTime
		if err := rows.Scan(&file, &c.inode, &c.modified, &c.oldest); err != nil {
			return err
		}
		saved[file] = c
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var fresh []poolItem
	for i, v := range items {
		c, ok := saved[v.file]
		delete(saved, v.file)
		if ok && c.inode == v.inode && c.modified == v.modified && c.oldest > 0 {
			items[i].archiveTime = c.oldest
		} else {
			items[i].archiveTime = sampledTime(v, limit)
			fresh = append(fresh, items[i])
		}
	}
	if len(fresh)+len(saved) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for file := range saved {
		if _, err := tx.Exec("DELETE FROM spacekeeper_archive WHERE path=?", file); err != nil {
			return err
		}
	}
	for _, v := range fresh {
		if _, err := tx.Exec("INSERT OR REPLACE INTO spacekeeper_archive VALUES(?,?,?,?,?)", v.file, v.inode, v.modified, limit, v.archiveTime); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Only the ordering timestamp is sampled. Eligibility still checks the entire
// tree, including ctime, and never relies on this value to clear a transfer.
func sampledTime(v poolItem, limit int) int64 {
	f, err := os.Open(v.file)
	if err != nil {
		return v.modified
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Sys().(*syscall.Stat_t).Ino != v.inode {
		return v.modified
	}
	var oldest int64
	for limit > 0 {
		files, err := f.ReadDir(limit)
		if len(files) == 0 || err != nil {
			break
		}
		for _, entry := range files {
			if !entry.Type().IsRegular() {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			ms := info.ModTime().UnixMilli()
			if oldest == 0 || ms < oldest {
				oldest = ms
			}
			limit--
		}
	}
	if oldest > 0 {
		return oldest
	}
	return v.modified
}

func openSectionCache(file string) (*sql.DB, error) {
	dir := path.Dir(file)
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return nil, fmt.Errorf("invalid cache directory %s", dir)
	}
	if st, err := os.Lstat(file); err == nil {
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("invalid cache file %s", file)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: file, RawQuery: "_busy_timeout=500&_synchronous=NORMAL"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS spacekeeper_sections(dir TEXT PRIMARY KEY,stamp INTEGER NOT NULL,expires INTEGER NOT NULL,entries BLOB NOT NULL)")
	if err == nil {
		_, err = db.Exec("CREATE TABLE IF NOT EXISTS spacekeeper_copies(destination TEXT PRIMARY KEY, source TEXT NOT NULL, disk TEXT NOT NULL, identity TEXT NOT NULL)")
	}
	if err == nil {
		_, err = db.Exec("CREATE TABLE IF NOT EXISTS spacekeeper_request_holds(destination TEXT PRIMARY KEY, expires INTEGER NOT NULL)")
	}
	if err == nil {
		_, err = db.Exec("DELETE FROM spacekeeper_sections WHERE expires<=?", time.Now().UnixNano())
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func readSection(db *sql.DB, dir string, stamp int64, now time.Time) (cachedSection, bool, error) {
	var data []byte
	var expires int64
	err := db.QueryRow("SELECT expires,entries FROM spacekeeper_sections WHERE dir=? AND stamp=? AND expires>?", dir, stamp, now.UnixNano()).Scan(&expires, &data)
	var entries []cachedRelease
	if err == sql.ErrNoRows {
		return cachedSection{}, false, nil
	}
	if err != nil {
		return cachedSection{}, false, err
	}
	if json.Unmarshal(data, &entries) != nil || expires > now.Add(10*time.Minute).UnixNano() {
		return cachedSection{}, false, nil
	}
	c := cachedSection{stamp: stamp, until: time.Unix(0, expires)}
	for _, e := range entries {
		name := string(e.Name)
		if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\x00") {
			return cachedSection{}, false, nil
		}
		if e.Inode == 0 {
			return cachedSection{}, false, nil
		}
		c.entries = append(c.entries, poolItem{file: path.Join(dir, name), modified: e.Modified, inode: e.Inode})
	}
	return c, true, nil
}

func writeSection(db *sql.DB, dir string, c cachedSection) error {
	entries := make([]cachedRelease, 0, len(c.entries))
	for _, v := range c.entries {
		entries = append(entries, cachedRelease{[]byte(path.Base(v.file)), v.modified, v.inode})
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT OR REPLACE INTO spacekeeper_sections(dir,stamp,expires,entries) VALUES(?,?,?,?)", dir, c.stamp, c.until.UnixNano(), data)
	return err
}
