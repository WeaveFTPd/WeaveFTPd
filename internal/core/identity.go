package core

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

func validTrustedBouncer(entry string) bool {
	if ip := net.ParseIP(entry); ip != nil {
		return !ip.IsUnspecified() && !ip.IsMulticast()
	}
	_, network, err := net.ParseCIDR(entry)
	if err != nil {
		return false
	}
	ones, _ := network.Mask.Size()
	return ones > 0
}

func (s *Session) trustedBouncer() bool {
	if s.Config == nil || s.Conn == nil {
		return false
	}
	// Always authenticate the transport peer, never an identity supplied by IDNT.
	host, _, err := net.SplitHostPort(s.Conn.RemoteAddr().String())
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	s.Config.rehashMu.RLock()
	defer s.Config.rehashMu.RUnlock()
	for _, entry := range s.Config.TrustedBouncers {
		if candidate := net.ParseIP(entry); candidate != nil && candidate.Equal(ip) {
			return true
		}
		if _, network, err := net.ParseCIDR(entry); err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Session) clientAddressIP() string {
	s.stateMu.RLock()
	ip := s.clientIP
	s.stateMu.RUnlock()
	if ip != "" {
		return ip
	}
	host, _, _ := net.SplitHostPort(s.Conn.RemoteAddr().String())
	return host
}

func validIdent(ident string) bool {
	if len(ident) == 0 || len(ident) > 128 {
		return false
	}
	for _, r := range ident {
		if r <= 32 || r >= 127 || r == '@' || r == ':' {
			return false
		}
	}
	return true
}

func parseIDNT(arg string) (string, string, error) {
	ident, host, ok := strings.Cut(arg, "@")
	if !ok || !validIdent(ident) || len(host) > 512 {
		return "", "", fmt.Errorf("invalid IDNT")
	}
	sep := strings.LastIndexByte(host, ':')
	if sep < 1 || sep == len(host)-1 {
		return "", "", fmt.Errorf("invalid IDNT address")
	}
	for _, r := range host[sep+1:] {
		if r <= 32 || r >= 127 {
			return "", "", fmt.Errorf("invalid IDNT hostname")
		}
	}
	ipText := host[:sep]
	if strings.HasPrefix(ipText, "[") && strings.HasSuffix(ipText, "]") {
		ipText = ipText[1 : len(ipText)-1]
	}
	ip := net.ParseIP(ipText)
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return "", "", fmt.Errorf("invalid IDNT IP")
	}
	if ident == "*" {
		ident = ""
	} // Bouncers use '*' when ident is unavailable.
	return ident, ip.String(), nil
}

func (s *Session) handleIDNT(args []string) {
	if !s.trustedBouncer() {
		fmt.Fprint(s.Conn, "530 IDNT is restricted to trusted bouncers.\r\n")
		return
	}
	if s.IsLogged || s.PendingUser != "" || s.User != nil || s.idntReceived {
		fmt.Fprint(s.Conn, "503 IDNT must precede USER and may only be sent once.\r\n")
		return
	}
	if len(args) != 1 {
		fmt.Fprint(s.Conn, "501 Invalid IDNT syntax.\r\n")
		return
	}
	ident, ip, err := parseIDNT(args[0])
	if err != nil {
		fmt.Fprint(s.Conn, "501 Invalid IDNT syntax.\r\n")
		return
	}
	s.stateMu.Lock()
	s.clientIP, s.clientIdent, s.idntReceived = ip, ident, true
	s.remoteAddress = net.JoinHostPort(ip, "0") // Original client port is not conveyed by IDNT.
	s.stateMu.Unlock()
	// glftpd-compatible IDNT is silent: a reply would be forwarded to the client.
}

func parseIdentResponse(line, remotePort, localPort string) (string, error) {
	parts := strings.SplitN(strings.TrimSpace(line), ":", 4)
	if len(parts) != 4 || !strings.EqualFold(strings.TrimSpace(parts[1]), "USERID") {
		return "", fmt.Errorf("ident response rejected")
	}
	ports := strings.Split(parts[0], ",")
	if len(ports) != 2 || strings.TrimSpace(ports[0]) != remotePort || strings.TrimSpace(ports[1]) != localPort {
		return "", fmt.Errorf("ident port pair mismatch")
	}
	ident := strings.TrimSpace(parts[3])
	if !validIdent(ident) || ident == "*" {
		return "", fmt.Errorf("invalid ident")
	}
	return ident, nil
}

func queryIdent(control net.Conn, timeout time.Duration) (string, error) {
	host, remotePort, err := net.SplitHostPort(control.RemoteAddr().String())
	if err != nil {
		return "", err
	}
	localHost, localPort, err := net.SplitHostPort(control.LocalAddr().String())
	if err != nil {
		return "", err
	}
	dialer := net.Dialer{Timeout: timeout, LocalAddr: &net.TCPAddr{IP: net.ParseIP(localHost)}}
	deadline := time.Now().Add(timeout)
	conn, err := dialer.Dial("tcp", net.JoinHostPort(host, "113"))
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return exchangeIdent(conn, remotePort, localPort, deadline)
}

func exchangeIdent(conn net.Conn, remotePort, localPort string, deadline time.Time) (string, error) {
	_ = conn.SetDeadline(deadline)
	if _, err := fmt.Fprintf(conn, "%s, %s\r\n", remotePort, localPort); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 1024)).ReadString('\n')
	if err != nil {
		return "", err
	}
	return parseIdentResponse(line, remotePort, localPort)
}

func (s *Session) loginIdentityAllowed(ip string) bool {
	if s.idntReceived && !s.trustedBouncer() {
		return false
	}
	if !s.User.IPAllowed(ip) {
		return false
	}
	if s.User.IPAllowedWithIdent(ip, s.clientIdent) {
		return true
	}
	if s.idntReceived || s.identQueried || s.Config == nil {
		return false
	}
	s.Config.rehashMu.RLock()
	enabled, seconds := s.Config.IdentEnabled, s.Config.IdentTimeout
	s.Config.rehashMu.RUnlock()
	if !enabled {
		return false
	}
	if seconds == 0 {
		seconds = 3
	}
	s.identQueried = true
	ident, err := queryIdent(s.Conn, time.Duration(seconds)*time.Second)
	if err == nil {
		s.clientIdent = ident
	}
	return s.User.IPAllowedWithIdent(ip, s.clientIdent)
}
