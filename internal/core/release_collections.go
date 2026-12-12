package core

import (
	"fmt"
	"path"
	"strings"
)

type ReleaseCollectionConfig struct {
	Enabled bool   `yaml:"enabled"`
	Name    string `yaml:"name"`
}

type ReleaseCollectionsConfig struct {
	Incomplete ReleaseCollectionConfig `yaml:"incomplete"`
	Nuked      ReleaseCollectionConfig `yaml:"nuked"`
}

func (c ReleaseCollectionsConfig) WithDefaults() ReleaseCollectionsConfig {
	if c.Incomplete.Name == "" {
		c.Incomplete.Name = "[Incomplete Releases]"
	}
	if c.Nuked.Name == "" {
		c.Nuked.Name = "[Nuked Releases]"
	}
	return c
}

func (c ReleaseCollectionsConfig) Validate() error {
	c = c.WithDefaults()
	for _, entry := range []ReleaseCollectionConfig{c.Incomplete, c.Nuked} {
		if entry.Name == "." || entry.Name == ".." || strings.ContainsAny(entry.Name, "/\\\r\n\x00") || strings.TrimSpace(entry.Name) != entry.Name {
			return fmt.Errorf("release_collections: names must be single root directory names")
		}
	}
	if strings.EqualFold(c.Incomplete.Name, c.Nuked.Name) {
		return fmt.Errorf("release_collections: names must be different")
	}
	return nil
}

// Collection entries must not disclose targets hidden by the normal LIST ACL.
func (s *Session) filterReleaseCollectionEntries(entries []MasterFileEntry) []MasterFileEntry {
	out := make([]MasterFileEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.CollectionLink && (s.ACLEngine == nil || !s.ACLEngine.CanPerform(s.User, "LIST", path.Join(s.Config.ACLBasePath, entry.LinkTarget))) {
			continue
		}
		out = append(out, entry)
	}
	return out
}
