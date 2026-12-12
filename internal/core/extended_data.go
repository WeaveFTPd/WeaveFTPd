package core

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

func (s *Session) dataIPAllowed(ip net.IP) bool {
	if s.Config == nil || !s.Config.RestrictDataPeer {
		return true
	}
	host, _, err := net.SplitHostPort(s.Conn.RemoteAddr().String())
	return err == nil && ip != nil && (ip.Equal(net.ParseIP(host)) || ip.Equal(net.ParseIP(s.clientAddressIP())))
}

func (s *Session) dataPeerAllowed(addr net.Addr) bool {
	host, _, err := net.SplitHostPort(addr.String())
	return err == nil && s.dataIPAllowed(net.ParseIP(host))
}

func parseEPRT(arg string) (net.IP, int, int) {
	if len(arg) < 5 || arg[0] < 33 || arg[0] > 126 {
		return nil, 0, 501
	}
	p := strings.Split(arg, string(arg[0]))
	if len(p) != 5 || p[0] != "" || p[4] != "" {
		return nil, 0, 501
	}
	if p[1] != "1" && p[1] != "2" {
		return nil, 0, 522
	}
	ip := net.ParseIP(p[2])
	if ip == nil || (p[1] == "1") != (ip.To4() != nil) {
		return nil, 0, 501
	}
	port, err := strconv.Atoi(p[3])
	if err != nil || port < 1024 || port > 65535 {
		return nil, 0, 501
	}
	return ip, port, 0
}

func (s *Session) handleEPRT(args []string) {
	s.clearActiveTransferSetup()
	s.clearPassiveTransferSetup()
	if len(args) != 1 {
		fmt.Fprint(s.Conn, "501 Invalid EPRT syntax.\r\n")
		return
	}
	ip, port, code := parseEPRT(args[0])
	if code == 522 {
		fmt.Fprint(s.Conn, "522 Network protocol not supported, use (1,2).\r\n")
		return
	}
	if code != 0 {
		fmt.Fprint(s.Conn, "501 Invalid EPRT address or port.\r\n")
		return
	}
	host, _, _ := net.SplitHostPort(s.Conn.RemoteAddr().String())
	if !s.dataIPAllowed(ip) || shouldRejectPortTarget(net.ParseIP(host), ip) {
		fmt.Fprint(s.Conn, "501 Data connection target is not allowed.\r\n")
		return
	}
	s.ActiveAddr = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	fmt.Fprint(s.Conn, "200 EPRT command successful.\r\n")
}

func (s *Session) handleEPSV(args []string) {
	s.clearActiveTransferSetup()
	s.clearPassiveTransferSetup()
	if len(args) > 1 {
		fmt.Fprint(s.Conn, "501 Invalid EPSV syntax.\r\n")
		return
	}
	if len(args) == 1 && strings.EqualFold(args[0], "ALL") {
		s.epsvOnly = true
		fmt.Fprint(s.Conn, "200 EPSV ALL accepted.\r\n")
		return
	}
	host, _, err := net.SplitHostPort(s.Conn.LocalAddr().String())
	if err != nil {
		fmt.Fprint(s.Conn, "425 Cannot determine local address.\r\n")
		return
	}
	family := "2"
	network := "tcp6"
	if net.ParseIP(host).To4() != nil {
		family = "1"
		network = "tcp4"
	}
	if len(args) == 1 && args[0] != family {
		fmt.Fprintf(s.Conn, "522 Network protocol not supported, use (%s).\r\n", family)
		return
	}
	if !hasPretForPassive(s) {
		fmt.Fprint(s.Conn, "500 PRET required before EPSV.\r\n")
		return
	}
	// EPSV uses the control endpoint, never a different slave address.
	if l, err := masterPassivePorts.listen(network, host, s.Config.PasvMin, s.Config.PasvMax, net.Listen); err == nil {
		s.DataListen = l
		s.nextDataTLSClientMode = false
		fmt.Fprintf(s.Conn, "229 Entering Extended Passive Mode (|||%d|)\r\n", l.Addr().(*net.TCPAddr).Port)
		return
	}
	fmt.Fprint(s.Conn, "425 Cannot open passive data connection.\r\n")
}
