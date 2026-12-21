package bot

import (
	"path/filepath"
	"strings"
	"sync"
	"time"

	"weaveftpd/internal/acl"
	"weaveftpd/internal/user"
	"weaveftpd/sitebot/internal/event"
)

type StaffACLConfig struct {
	Permissions    string   `yaml:"permissions"`
	UsersDir       string   `yaml:"users_dir"`
	Channel        string   `yaml:"channel"`
	InviteChannels []string `yaml:"invite_channels"`
	AutoOpUsers    []string `yaml:"auto_op_users"`
}

func (c *StaffACLConfig) allowed(name string) bool {
	if name == "" || c.UsersDir == "" || c.Permissions == "" || c.Channel == "" {
		return false
	}
	u, err := user.LoadTemplate(name, filepath.Join(c.UsersDir, name), nil)
	return err == nil && acl.AllowsRole(c.Permissions, "staff", u)
}

type staffSession struct {
	opChannels          []string
	user, host, channel string
	until               time.Time
}

type staffSessions struct {
	mu     sync.Mutex
	byNick map[string]staffSession
}

func (b *Bot) staffInvite(c *StaffACLConfig, evt *event.Event, nick string, channels []string) []string {
	if strings.ContainsAny(nick, " ,:!*?@\r\n\t") {
		return nil
	}
	name := evt.Data["inviter"]
	if name == "" || (evt.User != "" && evt.User != name) {
		return nil
	}
	// Extra staff invites do not enable staff commands in those channels.
	staff := []string{c.Channel}
	protected := map[string]bool{strings.ToLower(c.Channel): true}
	for _, raw := range c.InviteChannels {
		ch := strings.TrimSpace(raw)
		key := strings.ToLower(ch)
		if !strings.HasPrefix(ch, "#") || strings.ContainsAny(ch, " ,\r\n\t") || protected[key] {
			continue
		}
		protected[key] = true
		staff = append(staff, ch)
	}
	targets := channels[:0]
	for _, ch := range channels {
		if !protected[strings.ToLower(strings.TrimSpace(ch))] {
			targets = append(targets, ch)
		}
	}
	if !c.allowed(name) {
		return targets
	}
	targets = append(targets, staff...)
	var opChannels []string
	for _, account := range c.AutoOpUsers {
		if account == name && strings.EqualFold(name, nick) {
			opChannels = append([]string(nil), targets...)
		}
	}
	b.staffSessions.begin(name, nick, c.Channel, opChannels...)
	return targets
}

func (s *staffSessions) begin(name, nick, channel string, opChannels ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byNick == nil {
		s.byNick = make(map[string]staffSession)
	}
	for k, v := range s.byNick {
		if v.user == name || (v.host == "" && time.Now().After(v.until)) {
			delete(s.byNick, k)
		}
	}
	s.byNick[strings.ToLower(nick)] = staffSession{user: name, channel: channel, opChannels: opChannels, until: time.Now().Add(2 * time.Minute)}
}

func (s *staffSessions) observe(line string) {
	fields := strings.Fields(line)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], ":") {
		return
	}
	nick, host, client := strings.Cut(fields[0][1:], "!")
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.byNick) == 0 {
		return
	}
	switch fields[1] {
	case "PART":
		if len(fields) < 3 || !strings.EqualFold(fields[2], s.byNick[strings.ToLower(nick)].channel) {
			return
		}
		fallthrough
	case "QUIT", "NICK", "CHGHOST":
		delete(s.byNick, strings.ToLower(nick))
		return
	case "KICK":
		if len(fields) >= 4 {
			delete(s.byNick, strings.ToLower(fields[3]))
		}
		return
	case "JOIN", "PRIVMSG":
		// An existing member will not JOIN again. Bind the fresh FTP invite
		// to the actual staff-channel prefix, not an operator's USERHOST view.
		if !client || len(fields) < 3 {
			return
		}
	default:
		return
	}
	key := strings.ToLower(nick)
	v, ok := s.byNick[key]
	if !ok || time.Now().After(v.until) || !strings.Contains(host, "@") {
		return
	}
	if !strings.EqualFold(strings.TrimPrefix(fields[2], ":"), v.channel) {
		return
	}
	if v.host != "" {
		return
	}
	v.host = host
	s.byNick[key] = v
}

func (s *staffSessions) lookup(nick, host string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.byNick[strings.ToLower(nick)]
	if host == "" || v.host != host {
		return ""
	}
	return v.user
}
