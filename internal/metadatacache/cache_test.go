package metadatacache

import (
	"fmt"
	"testing"
	"time"
)

func TestCacheSuccessNegativeAndTransient(t *testing.T) {
	for _, tc := range []struct {
		message string
		calls   int
	}{{"", 1}, {"no results", 1}, {"Show: HTTP 404", 1}, {"HTTP 503", 2}, {"timeout", 2}} {
		t.Run(tc.message, func(t *testing.T) {
			var c Cache[int]
			calls := 0
			load := func() (int, error) {
				calls++
				if tc.message != "" {
					return 0, fmt.Errorf("%s", tc.message)
				}
				return 42, nil
			}
			c.Get("title", load)
			c.Get("title", load)
			if calls != tc.calls {
				t.Fatalf("calls=%d want %d", calls, tc.calls)
			}
		})
	}
}
func TestCacheExpiryAndBound(t *testing.T) {
	var c Cache[int]
	load := func() (int, error) { return 1, nil }
	for i := 0; i < 1100; i++ {
		c.Get(fmt.Sprint(i), load)
	}
	if len(c.entries) > 1024 {
		t.Fatal("cache unbounded")
	}
	c.entries["expired"] = entry[int]{expires: time.Now().Add(-time.Second)}
	v, _ := c.Get("expired", load)
	if v != 1 {
		t.Fatal("expired entry used")
	}
}
