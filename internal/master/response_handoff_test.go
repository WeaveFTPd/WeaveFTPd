package master

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"weaveftpd/internal/protocol"
)

func waitResponseTest(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for response test synchronization")
		}
		runtime.Gosched()
	}
}

func TestResponseHandoffRegistersWhileEarlyResponseIsRouting(t *testing.T) {
	rs := &RemoteSlave{}
	reply := &protocol.AsyncResponse{Index: "early"}
	// Pause routing after it has found no waiter, before buffering the response.
	rs.remergeStateMu.Lock()
	locked := true
	defer func() {
		if locked {
			rs.remergeStateMu.Unlock()
		}
	}()
	routed := make(chan struct{})
	go func() { rs.routeResponse("early", reply); close(routed) }()
	waitResponseTest(t, func() bool {
		if rs.responseMu.TryLock() {
			rs.responseMu.Unlock()
			return false
		}
		return true
	})
	done := make(chan error, 1)
	go func() {
		got, err := rs.FetchResponse("early", time.Second)
		if err == nil && got != reply {
			err = fmt.Errorf("wrong reply: %v", got)
		}
		done <- err
	}()
	// Registration cannot pass the response that is being buffered.
	select {
	case err := <-done:
		t.Fatalf("waiter returned before routing completed: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	_, registered := rs.pendingCmds.Load("early")
	rs.remergeStateMu.Unlock()
	locked = false
	<-routed
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if registered {
		t.Fatal("waiter registration overtook early-response buffering")
	}
	if _, ok := rs.earlyResponses.Load("early"); ok {
		t.Fatal("response stranded in early buffer")
	}
}

func TestResponseHandoffConcurrentRequests(t *testing.T) {
	rs := &RemoteSlave{}
	var wg sync.WaitGroup
	for i := 0; i < 1000; i++ {
		index := fmt.Sprint(i)
		reply := &protocol.AsyncResponse{Index: index}
		wg.Add(2)
		go func() { defer wg.Done(); rs.routeResponse(index, reply) }()
		go func() {
			defer wg.Done()
			got, err := rs.FetchResponse(index, 2*time.Second)
			if err != nil || got != reply {
				t.Errorf("request %s: got %v, error %v", index, got, err)
			}
		}()
	}
	wg.Wait()
	rs.pendingCmds.Range(func(k, v interface{}) bool { t.Errorf("pending request left: %v", k); return true })
	rs.earlyResponses.Range(func(k, v interface{}) bool { t.Errorf("early response left: %v", k); return true })
}

func TestResponseHandoffTimeoutAndSlaveError(t *testing.T) {
	rs := &RemoteSlave{}
	if _, err := rs.FetchResponse("timeout", time.Millisecond); err == nil || !strings.Contains(err.Error(), "timeout waiting") {
		t.Fatalf("unexpected timeout: %v", err)
	}
	if _, ok := rs.pendingCmds.Load("timeout"); ok {
		t.Fatal("timed-out waiter not removed")
	}
	rs.routeResponse("error", &protocol.AsyncResponseError{Index: "error", Message: "listen failed"})
	if _, err := rs.FetchResponse("error", time.Second); err == nil || !strings.Contains(err.Error(), "listen failed") {
		t.Fatalf("unexpected slave error: %v", err)
	}
}

func TestResponseHandoffDisconnectUnblocksAndRejectsNewWaiters(t *testing.T) {
	rs := &RemoteSlave{}
	rs.online.Store(true)
	done := make(chan error, 1)
	go func() { _, err := rs.FetchResponse("waiting", time.Second); done <- err }()
	waitResponseTest(t, func() bool { _, ok := rs.pendingCmds.Load("waiting"); return ok })
	rs.routeResponse("buffered", &protocol.AsyncResponse{Index: "buffered"})
	rs.SetOffline("test")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "connection closed") {
		t.Fatalf("unexpected disconnect: %v", err)
	}
	if _, err := rs.FetchResponse("new", time.Second); err == nil || !strings.Contains(err.Error(), "connection closed") {
		t.Fatalf("new waiter after disconnect: %v", err)
	}
	rs.routeResponse("late", &protocol.AsyncResponse{Index: "late"})
	rs.earlyResponses.Range(func(k, v interface{}) bool { t.Errorf("response retained after disconnect: %v", k); return true })
}

func TestResponseHandoffDisconnectDuringRegistration(t *testing.T) {
	for i := 0; i < 100; i++ {
		rs := &RemoteSlave{}
		rs.online.Store(true)
		rs.responseMu.Lock()
		result := make(chan error, 1)
		stopped := make(chan struct{})
		go func() { _, err := rs.FetchResponse("new", time.Second); result <- err }()
		go func() { rs.SetOffline("test"); close(stopped) }()
		for rs.IsOnline() {
			runtime.Gosched()
		}
		rs.responseMu.Unlock()
		<-stopped
		if err := <-result; err == nil || !strings.Contains(err.Error(), "connection closed") {
			t.Fatalf("registration race: %v", err)
		}
	}
}
