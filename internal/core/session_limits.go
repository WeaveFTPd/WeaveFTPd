package core

import (
	"sync/atomic"
	"time"
)

var acceptedControlConnections atomic.Int64

func commandNeedsLogin(cmd string) bool {
	switch cmd {
	case "USER", "PASS", "IDNT", "AUTH", "PBSZ", "PROT", "FEAT", "SYST", "OPTS", "QUIT", "NOOP":
		return false
	default:
		return true
	}
}

func acquireControlConnection(limit int) bool {
	for {
		n := acceptedControlConnections.Load()
		if limit > 0 && n >= int64(limit) {
			return false
		}
		if acceptedControlConnections.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (s *Session) commandReadDeadline(now time.Time) time.Time {
	seconds := s.Config.LoginTimeout
	base := s.StartedAt
	if s.IsLogged {
		seconds = s.Config.IdleTimeout
		s.stateMu.RLock()
		base = s.LastCommandAt
		s.stateMu.RUnlock()
		if seconds == 0 {
			seconds = 900
		}
	} else if seconds == 0 {
		seconds = 60
	}
	if seconds < 0 {
		return time.Time{}
	}
	return base.Add(time.Duration(seconds) * time.Second)
}
