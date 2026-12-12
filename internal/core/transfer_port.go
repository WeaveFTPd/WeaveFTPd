package core

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

func parsePortTarget(arg string) (net.IP, int, error) {
	parts := strings.Split(strings.TrimSpace(arg), ",")
	if len(parts) != 6 {
		return nil, 0, fmt.Errorf("syntax")
	}
	ipParts := make([]string, 4)
	for i := 0; i < 4; i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || n < 0 || n > 255 {
			return nil, 0, fmt.Errorf("syntax")
		}
		ipParts[i] = strconv.Itoa(n)
	}
	p1, err := strconv.Atoi(strings.TrimSpace(parts[4]))
	if err != nil || p1 < 0 || p1 > 255 {
		return nil, 0, fmt.Errorf("syntax")
	}
	p2, err := strconv.Atoi(strings.TrimSpace(parts[5]))
	if err != nil || p2 < 0 || p2 > 255 {
		return nil, 0, fmt.Errorf("syntax")
	}
	ip := net.ParseIP(strings.Join(ipParts, ".")).To4()
	if ip == nil {
		return nil, 0, fmt.Errorf("syntax")
	}
	port := p1*256 + p2
	if port < 1024 {
		return nil, 0, fmt.Errorf("privileged data port is not allowed")
	}
	return ip, port, nil
}

func shouldRejectPortTarget(controlIP, dataIP net.IP) bool {
	if controlIP == nil || dataIP == nil {
		return false
	}
	if dataIP.IsUnspecified() || dataIP.IsMulticast() {
		return true
	}
	if dataIP.IsLoopback() && !controlIP.IsLoopback() {
		return true
	}
	if dataIP.IsLinkLocalUnicast() && !controlIP.IsLinkLocalUnicast() {
		return true
	}
	return dataIP.IsPrivate() && !controlIP.IsPrivate()
}

func portTargetWarnings(controlIP, dataIP net.IP) []string {
	if controlIP == nil || dataIP == nil {
		return nil
	}
	var warnings []string
	if dataIP.IsLoopback() {
		warnings = append(warnings, "Ok, but distributed transfers won't work with local addresses")
	}
	if !dataIP.Equal(controlIP) {
		warnings = append(warnings, fmt.Sprintf("FXP allowed. If you're not FXPing then set your IP to %s", controlIP.String()))
	}
	return warnings
}
