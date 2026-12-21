package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Staff commands run as a shared FTP account, not the IRC sender.
func CheckStaffTarget(dir, name string, create bool) error {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\: \t\r\n") || strings.EqualFold(name, "default.user") {
		return fmt.Errorf("invalid account")
	}
	if create {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("cannot verify accounts")
		}
		for _, e := range entries {
			if strings.EqualFold(e.Name(), name) {
				return fmt.Errorf("account already exists")
			}
		}
		name = "default.user"
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("cannot verify account")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot verify account")
	}
	return CheckStaffFlags(data)
}

func CheckStaffFlags(data []byte) error {
	known := false
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch strings.ToUpper(f[0]) {
		case "GROUP", "PRIMARY", "PRIMARY_GROUP":
			if strings.EqualFold(f[1], "SiteOP") {
				return fmt.Errorf("protected SiteOP account")
			}
			known = true
		case "FLAGS":
			if strings.Contains(f[1], "1") {
				return fmt.Errorf("protected SiteOP account")
			}
			known = true
		}
	}
	if !known {
		return fmt.Errorf("cannot verify account")
	}
	return nil
}
