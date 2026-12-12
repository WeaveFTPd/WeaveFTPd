package core

import (
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
)

type passivePortAllocator struct{ next atomic.Uint64 }

var masterPassivePorts passivePortAllocator

func (a *passivePortAllocator) listen(network, host string, min, max int, bind func(string, string) (net.Listener, error)) (net.Listener, error) {
	if min == 0 && max == 0 {
		return bind(network, net.JoinHostPort(host, "0"))
	}
	if min < 1 || max < min || max > 65535 {
		return nil, fmt.Errorf("invalid passive port range")
	}
	span := uint64(max - min + 1)
	start := (a.next.Add(1) - 1) % span
	for i := uint64(0); i < span; i++ {
		port := min + int((start+i)%span)
		if l, err := bind(network, net.JoinHostPort(host, strconv.Itoa(port))); err == nil {
			return l, nil
		}
	}
	return nil, fmt.Errorf("no available passive port in range %d-%d", min, max)
}
