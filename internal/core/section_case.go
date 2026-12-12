package core

import (
	"fmt"
	"path"
	"strings"
)

// ValidateSectionWritePath does not rewrite paths: existing differently cased
// directories may contain different files and must remain readable for recovery.
func (c *Config) ValidateSectionWritePath(p string) error {
	if c == nil {
		return nil
	}
	p = path.Clean("/" + strings.TrimPrefix(p, "/"))
	for _, raw := range c.SectionContainers {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		container := path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(raw), "/"))
		prefix := strings.TrimRight(container, "/") + "/"
		if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(prefix)) || p == container {
			continue
		}
		allowed := false
		for _, rawSection := range c.Sections {
			section := path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(rawSection), "/"))
			if !strings.HasPrefix(strings.ToLower(section), strings.ToLower(prefix)) || strings.EqualFold(section, container) {
				continue
			}
			if strings.EqualFold(p, section) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(section)+"/") || strings.HasPrefix(strings.ToLower(section), strings.ToLower(p)+"/") {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("unconfigured section below %s: use a section from sections in config.yml", container)
		}
	}
	if !c.StrictSectionCase {
		return nil
	}
	best, exact := "", false
	for _, raw := range c.Sections {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		section := path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(raw), "/"))
		if section == "/" || len(p) < len(section) {
			continue
		}
		prefix := p[:len(section)]
		if (len(p) != len(section) && p[len(section)] != '/') || !strings.EqualFold(prefix, section) {
			continue
		}
		if len(section) > len(best) {
			best, exact = section, prefix == section
		} else if len(section) == len(best) && prefix == section {
			best, exact = section, true
		}
	}
	if best != "" && !exact {
		return fmt.Errorf("section path case mismatch: use %s", best)
	}
	return nil
}
