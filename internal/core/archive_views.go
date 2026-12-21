package core

import (
	"fmt"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
	"weaveftpd/internal/zipscript"
)

// Listing rules also work with an external mover or Spacekeeper in dry-run.
func loadArchiveViews(cfg *Config) error {
	p := cfg.Plugins["spacekeeper"]
	if p == nil {
		return nil
	}
	var views []zipscript.StatusPath
	for _, raw := range sliceRules(p["rules"]) {
		r, _ := raw.(map[string]interface{})
		if r["show_status"] != true {
			continue
		}
		dst, _ := r["destination"].(string)
		paths := sliceRules(r["paths"])
		if r["action"] != "archive_oldest" || len(paths) != 1 {
			return fmt.Errorf("spacekeeper show_status needs one archive_oldest source pattern")
		}
		pattern, _ := paths[0].(string)
		suffix := "/*"
		if r["destination_dated"] == true {
			suffix = "/*/*"
		}
		if !strings.HasSuffix(pattern, suffix) {
			return fmt.Errorf("spacekeeper show_status: expected %s suffix on %q", suffix, pattern)
		}
		views = append(views, zipscript.StatusPath{Archive: dst, Source: strings.TrimSuffix(pattern, suffix)})
	}
	if raw := p["archive_views"]; raw != nil {
		data, err := yaml.Marshal(raw)
		if err != nil {
			return err
		}
		var external []zipscript.StatusPath
		if err := yaml.Unmarshal(data, &external); err != nil {
			return fmt.Errorf("spacekeeper archive_views: %w", err)
		}
		views = append(views, external...)
	}
	for _, v := range views {
		for _, prefix := range []string{v.Archive, v.Source} {
			if !path.IsAbs(prefix) || strings.ContainsAny(prefix, "*?") || path.Clean(prefix) != strings.TrimSuffix(prefix, "/") && prefix != "/" {
				return fmt.Errorf("spacekeeper: expected absolute FTP prefix, got %q", prefix)
			}
		}
	}
	cfg.Zipscript.List.StatusPaths = views
	return nil
}

func sliceRules(v interface{}) []interface{} {
	items, _ := v.([]interface{})
	return items
}
