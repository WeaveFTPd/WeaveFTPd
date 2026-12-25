package spacekeeper

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"
	"time"
)

type filledRequests struct {
	dir, prefix string
	age         time.Duration
	routes      []requestRoute
}

type requestRoute struct {
	match   *regexp.Regexp
	section rule
}

func (p *archivePool) parseRequests(raw any, rules []rule, sources []string) (*filledRequests, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("filled_requests must be a mapping")
	}
	if !boolConfig(m, "enabled", false) {
		return nil, nil
	}
	q := &filledRequests{dir: stringValue(m, "dir", ""), prefix: stringValue(m, "prefix", "")}
	hours := intValue(m, "after_hours", 48)
	if hours < 1 || hours > 87600 || !path.IsAbs(q.dir) || path.Clean(q.dir) != q.dir || !strings.HasPrefix(q.dir, strings.TrimSuffix(p.sourceMount, "/")+"/") || q.dir == p.sourceMount || overlap(p.mount, q.dir) || q.prefix == "" || strings.ContainsAny(q.prefix, "/\\") || p.index != "" {
		return nil, fmt.Errorf("invalid filled_requests directory, prefix, age or inventory")
	}
	for _, s := range sources {
		if overlap(s, q.dir) {
			return nil, fmt.Errorf("filled_requests overlaps %s", s)
		}
	}
	q.age = time.Duration(hours) * time.Hour
	routes, _ := m["routes"].([]any)
	for _, raw := range routes {
		route, _ := raw.(map[string]any)
		name, pattern := stringValue(route, "rule", ""), stringValue(route, "match", "")
		re, err := regexp.Compile("(?i)" + pattern)
		if err != nil || pattern == "" || name == "" {
			return nil, fmt.Errorf("invalid filled_requests route %q", name)
		}
		var matches []rule
		for _, r := range rules {
			if r.Name == name {
				matches = append(matches, r)
			}
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("unknown or ambiguous filled_requests rule %q", name)
		}
		q.routes = append(q.routes, requestRoute{re, matches[0]})
	}
	if len(q.routes) == 0 {
		return nil, fmt.Errorf("filled_requests requires routes")
	}
	return q, nil
}

// Only age-driven requests can pass the normal source free-space stop.
func (v poolItem) target(h *Handler) int64 {
	if v.request {
		return math.MaxInt64
	}
	return h.rules[0].TargetFreeBytes
}
