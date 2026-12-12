// Package metadatacache bounds repeated title lookups without caching transient failures.
package metadatacache

import (
	"strings"
	"sync"
	"time"
)

type entry[T any] struct {
	value   T
	err     error
	expires time.Time
}
type Cache[T any] struct {
	mu      sync.Mutex
	entries map[string]entry[T]
}

func (c *Cache[T]) Get(key string, lookup func() (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.expires) {
		return e.value, e.err
	}
	value, err := lookup()
	ttl := time.Hour
	if err != nil {
		message := err.Error()
		if message != "no results" && message != "no safe match" && !strings.HasSuffix(message, ": HTTP 404") && !strings.HasSuffix(message, ": no results") && !strings.HasSuffix(message, ": no safe match") {
			return value, err
		}
		ttl = 5 * time.Minute
	}
	if c.entries == nil {
		c.entries = make(map[string]entry[T])
	}
	if len(c.entries) >= 1024 {
		for old := range c.entries {
			delete(c.entries, old)
			break
		}
	}
	c.entries[key] = entry[T]{value, err, time.Now().Add(ttl)}
	return value, err
}
