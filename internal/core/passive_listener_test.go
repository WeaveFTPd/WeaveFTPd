package core

import (
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type passiveTestListener struct{ net.Listener }

func TestPassivePortsRotateAndWrap(t *testing.T) {
	a := &passivePortAllocator{}
	var got []string
	bind := func(_, addr string) (net.Listener, error) {
		got = append(got, addr)
		return &passiveTestListener{}, nil
	}
	for i := 0; i < 4; i++ {
		if _, err := a.listen("tcp4", "127.0.0.1", 30000, 30002, bind); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"127.0.0.1:30000", "127.0.0.1:30001", "127.0.0.1:30002", "127.0.0.1:30000"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestPassivePortsBusyAndInvalidRanges(t *testing.T) {
	a := &passivePortAllocator{}
	var got []string
	bind := func(_, addr string) (net.Listener, error) { got = append(got, addr); return nil, fmt.Errorf("busy") }
	if _, err := a.listen("tcp6", "::1", 30000, 30002, bind); err == nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
	got = nil
	if _, err := a.listen("tcp", "", 40000, 30000, bind); err == nil || len(got) != 0 {
		t.Fatal("invalid range attempted bind")
	}
	if _, err := a.listen("tcp", "", 1, 65536, bind); err == nil {
		t.Fatal("oversized range")
	}
}

func TestPassivePortsConcurrent(t *testing.T) {
	a := &passivePortAllocator{}
	counts := map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	bind := func(_, addr string) (net.Listener, error) {
		mu.Lock()
		counts[addr]++
		mu.Unlock()
		return &passiveTestListener{}, nil
	}
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = a.listen("tcp", "", 30000, 30003, bind) }()
	}
	wg.Wait()
	if len(counts) != 4 {
		t.Fatal(counts)
	}
	for _, count := range counts {
		if count != 10 {
			t.Fatal(counts)
		}
	}
}

func TestValidationCollectsPolicyErrorsAndHandlesNil(t *testing.T) {
	var nilConfig *Config
	if nilConfig.Validate() == nil {
		t.Fatal("nil config accepted")
	}
	c := &Config{IdentTimeout: 31, TrustedBouncers: []string{"*"}, CreditRules: []CreditRule{{Path: "relative"}}}
	err := c.Validate()
	if err == nil {
		t.Fatal("invalid config accepted")
	}
	for _, field := range []string{"ident_timeout", "trusted_bouncers", "credit_rules", "mode"} {
		if !strings.Contains(err.Error(), field) {
			t.Fatalf("missing %s: %v", field, err)
		}
	}
}
