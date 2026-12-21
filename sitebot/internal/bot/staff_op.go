package bot

import (
	"log"
	"strings"
)

func (b *Bot) observeStaff(line string) {
	fields := strings.Fields(line)
	if len(fields) < 3 || (fields[1] != "JOIN" && fields[1] != "PRIVMSG") {
		b.staffSessions.observe(line)
		return
	}
	nick, host, ok := strings.Cut(strings.TrimPrefix(fields[0], ":"), "!")
	if !ok || !strings.HasPrefix(fields[0], ":") {
		return
	}
	s := &b.staffSessions
	first := s.lookup(nick, host) == ""
	s.observe(line)
	if !first && fields[1] != "JOIN" {
		return
	}
	s.mu.Lock()
	v := s.byNick[strings.ToLower(nick)]
	s.mu.Unlock()
	if host == "" || v.host != host || len(v.opChannels) == 0 {
		return
	}
	b.Config.rehashMu.RLock()
	cfg := b.Config.StaffACL
	b.Config.rehashMu.RUnlock()
	if cfg == nil || !cfg.allowed(v.user) {
		return
	}
	for _, name := range cfg.AutoOpUsers {
		if name != v.user {
			continue
		}
		for _, ch := range v.opChannels {
			ch = strings.TrimSpace(ch)
			if !strings.HasPrefix(ch, "#") || strings.ContainsAny(ch, " ,\r\n\t") {
				continue
			}
			if !first && !strings.EqualFold(ch, strings.TrimPrefix(fields[2], ":")) {
				continue
			}
			if err := b.IRC.SendRaw("MODE " + ch + " +o " + nick); err != nil {
				log.Printf("[Bot] Auto-op failed for %s on %s: %v", nick, ch, err)
			}
		}
		return
	}
}
