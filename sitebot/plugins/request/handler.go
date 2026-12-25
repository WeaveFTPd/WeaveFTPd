package request

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"weaveftpd/sitebot/internal/event"
	"weaveftpd/sitebot/internal/plugin"
	tmpl "weaveftpd/sitebot/internal/template"
)

type Plugin struct {
	autoSend      func(string, string) error
	stop, done    chan struct{}
	host          string
	port          int
	user          string
	password      string
	useTLS        bool
	insecure      bool
	timeout       time.Duration
	replyTarget   string
	channels      []string
	staffChannels []string
	staffHosts    []string
	theme         *tmpl.Theme
}

type reqTopEntry struct {
	Rank  string
	User  string
	Fills int
}

var reqTopEntryRE = regexp.MustCompile(`^\[\s*([0-9]+)\]\s+(.+?)\s+-\s+([0-9]+)\s+fill\(s\)$`)

func New() *Plugin {
	return &Plugin{
		host:          "127.0.0.1",
		port:          2121,
		user:          "weaveftpd",
		useTLS:        true,
		insecure:      true,
		timeout:       10 * time.Second,
		replyTarget:   "channel",
		channels:      []string{},
		staffChannels: []string{"#weaveftpd-staff"},
	}
}

func (p *Plugin) Name() string { return "Request" }

func (p *Plugin) Initialize(config map[string]interface{}) error {
	if themeFile, ok := config["theme_file"].(string); ok && strings.TrimSpace(themeFile) != "" {
		th, err := tmpl.LoadTheme(themeFile)
		if err == nil {
			p.theme = th
		}
	}

	cfg := plugin.ConfigSection(config, "request")
	if s, ok := stringConfig(cfg, config, "host", "request_host"); ok && strings.TrimSpace(s) != "" {
		p.host = strings.TrimSpace(s)
	}
	if n := intConfig(configValue(cfg, config, "port", "request_port"), p.port); n > 0 {
		p.port = n
	}
	if s, ok := stringConfig(cfg, config, "user", "request_user"); ok && strings.TrimSpace(s) != "" {
		p.user = strings.TrimSpace(s)
	}
	if s, ok := stringConfig(cfg, config, "password", "request_password"); ok {
		p.password = s
	}
	if b, ok := boolConfig(configValue(cfg, config, "tls", "request_tls")); ok {
		p.useTLS = b
	}
	if b, ok := boolConfig(configValue(cfg, config, "insecure_skip_verify", "request_insecure_skip_verify")); ok {
		p.insecure = b
	}
	if n := intConfig(configValue(cfg, config, "timeout_seconds", "request_timeout_seconds"), 0); n > 0 {
		p.timeout = time.Duration(n) * time.Second
	}
	if raw, ok := configValueOK(cfg, config, "channels", "request_channels"); ok {
		p.channels = plugin.ToStringSlice(raw, p.channels)
	}
	if raw, ok := configValueOK(cfg, config, "staff_channels", "request_staff_channels"); ok {
		p.staffChannels = plugin.ToStringSlice(raw, p.staffChannels)
	}
	if raw, ok := configValueOK(cfg, config, "staff_hosts", "request_staff_hosts"); ok {
		p.staffHosts = plugin.ToStringSlice(raw, p.staffHosts)
	}
	if s, ok := stringConfig(cfg, config, "reply_target", "request_reply_target"); ok && strings.TrimSpace(s) != "" {
		p.replyTarget = strings.ToLower(strings.TrimSpace(s))
	}
	if enabled, _ := boolConfig(configValue(cfg, config, "auto_enabled", "request_auto_enabled")); enabled {
		hours := intConfig(configValue(cfg, config, "auto_interval_hours", "request_auto_interval_hours"), 12)
		lead := intConfig(configValue(cfg, config, "auto_lead_minutes", "request_auto_lead_minutes"), 0)
		channel, _ := stringConfig(cfg, config, "auto_channel", "request_auto_channel")
		evt := &event.Event{Data: map[string]string{"channel": channel}}
		if hours < 1 || hours > 8760 || lead < 0 || lead >= hours*60 || p.autoSend == nil || !strings.HasPrefix(channel, "#") || strings.ContainsAny(channel, " ,\r\n") || !p.channelAllowed(evt) {
			return fmt.Errorf("invalid request auto-announce channel, sender or interval")
		}
		p.stop, p.done = make(chan struct{}), make(chan struct{})
		go p.reminders(evt, time.Duration(hours)*time.Hour, time.Duration(lead)*time.Minute)
	}
	return nil
}

func (p *Plugin) SetAutoSender(send func(string, string) error) { p.autoSend = send }

func (p *Plugin) Close() error {
	if p.stop != nil {
		close(p.stop)
		<-p.done
		p.stop = nil
	}
	return nil
}

func (p *Plugin) reminders(evt *event.Event, interval, lead time.Duration) {
	defer close(p.done)
	next := time.Now().Add(interval - lead)
	timer := time.NewTimer(time.Until(next))
	defer timer.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-timer.C:
			lines, err := p.runSITE("REQUESTS")
			if err == nil {
				p.sendOpen(evt, lines)
			}
			for !next.After(time.Now()) {
				next = next.Add(interval)
			}
			timer.Reset(time.Until(next))
		}
	}
}

func (p *Plugin) sendOpen(evt *event.Event, lines []string) {
	// SITE REQUESTS returns one line when empty. Never broadcast diagnostics.
	if len(lines) < 3 || !strings.HasPrefix(lines[0], "Current Requests on ") {
		return
	}
	for _, out := range p.commandResponse(evt, "REQUESTS", lines) {
		select {
		case <-p.stop:
			return
		default:
		}
		if err := p.autoSend(evt.Data["channel"], out.Text); err != nil {
			return
		}
	}
}

func (p *Plugin) OnEvent(evt *event.Event) ([]plugin.Output, error) {
	if evt.Type != event.EventCommand {
		return nil, nil
	}
	cmd := strings.ToLower(strings.TrimSpace(evt.Data["command"]))
	args := strings.TrimSpace(evt.Data["args"])
	siteArgs := ""
	displayArgs := ""

	switch cmd {
	case "request":
		if args == "" {
			vars := map[string]string{"command": cmd, "response": "!request <request> [-for:<user>]"}
			return p.reply(evt, p.render("REQUESTCMD_USAGE", vars, "REQUEST: Usage: !request <request> [-for:<user>]")), nil
		}
		siteArgs = "REQUEST -by:" + evt.User + " " + args
		displayArgs = "REQUEST " + args
	case "requests":
		siteArgs = "REQUESTS " + args
		displayArgs = strings.TrimSpace(siteArgs)
	case "reqfill", "reqfilled":
		if args == "" {
			vars := map[string]string{"command": cmd, "response": "!reqfill <number|request>"}
			return p.reply(evt, p.render("REQUESTCMD_USAGE", vars, "REQUEST: Usage: !reqfill <number|request>")), nil
		}
		siteArgs = "REQFILL -by:" + evt.User + " " + args
		displayArgs = "REQFILL " + args
	case "reqtop":
		siteArgs = "REQTOP " + args
		displayArgs = strings.TrimSpace(siteArgs)
	case "reqdel":
		if args == "" {
			vars := map[string]string{"command": cmd, "response": "!reqdel <number|request>"}
			return p.reply(evt, p.render("REQUESTCMD_USAGE", vars, "REQUEST: Usage: !reqdel <number|request>")), nil
		}
		siteArgs = "REQDEL -by:" + evt.User + " " + args
		displayArgs = "REQDEL " + args
	case "reqwipe":
		if !p.canStaff(evt) {
			vars := map[string]string{"user": evt.User, "response": "staff command only."}
			return p.reply(evt, p.render("REQUESTCMD_DENIED", vars, "REQUEST: staff command only.")), nil
		}
		if args == "" {
			vars := map[string]string{"command": cmd, "response": "!reqwipe <number|request>"}
			return p.reply(evt, p.render("REQUESTCMD_USAGE", vars, "REQUEST: Usage: !reqwipe <number|request>")), nil
		}
		siteArgs = "REQWIPE " + args
		displayArgs = siteArgs
	default:
		return nil, nil
	}

	if !p.channelAllowed(evt) && !p.canStaff(evt) {
		vars := map[string]string{"user": evt.User, "response": "command not enabled in this channel."}
		return p.reply(evt, p.render("REQUESTCMD_DENIED", vars, "REQUEST: command not enabled in this channel.")), nil
	}

	siteArgs = normalizeSiteArgs(siteArgs)
	responseLines, err := p.runSITE(siteArgs)
	response := responseText(responseLines)
	vars := map[string]string{
		"command":  normalizeSiteArgs(displayArgs),
		"response": response,
		"error":    "",
		"user":     evt.User,
		"channel":  evt.Data["channel"],
	}
	if err != nil {
		vars["error"] = err.Error()
		if response == "" {
			response = err.Error()
		}
		vars["response"] = response
		return p.reply(evt, p.render("REQUESTCMD_ERROR", vars, "REQUEST: SITE "+vars["command"]+" failed: "+response)), nil
	}
	return p.commandResponse(evt, vars["command"], responseLines), nil
}

func (p *Plugin) runSITE(siteArgs string) ([]string, error) {
	addr := net.JoinHostPort(p.host, strconv.Itoa(p.port))
	rawConn, err := net.DialTimeout("tcp", addr, p.timeout)
	if err != nil {
		return nil, err
	}
	defer rawConn.Close()
	_ = rawConn.SetDeadline(time.Now().Add(p.timeout))

	conn := rawConn
	reader := bufio.NewReader(conn)
	if _, _, err := readFTPResponse(reader); err != nil {
		return nil, err
	}

	if p.useTLS {
		if err := writeFTPCommand(conn, "AUTH TLS"); err != nil {
			return nil, err
		}
		code, lines, err := readFTPResponse(reader)
		if err != nil {
			return nil, err
		}
		if code < 200 || code >= 400 {
			clean := responseLines(lines)
			return clean, fmt.Errorf("AUTH TLS failed: %s", responseText(clean))
		}
		tlsConn := tls.Client(conn, &tls.Config{ServerName: p.host, InsecureSkipVerify: p.insecure})
		if err := tlsConn.Handshake(); err != nil {
			return nil, err
		}
		conn = tlsConn
		reader = bufio.NewReader(conn)
	}

	if err := writeFTPCommand(conn, "USER "+p.user); err != nil {
		return nil, err
	}
	code, lines, err := readFTPResponse(reader)
	if err != nil {
		return nil, err
	}
	if code == 331 {
		if err := writeFTPCommand(conn, "PASS "+p.password); err != nil {
			return nil, err
		}
		code, lines, err = readFTPResponse(reader)
		if err != nil {
			return nil, err
		}
	}
	if code < 200 || code >= 300 {
		clean := responseLines(lines)
		return clean, fmt.Errorf("login failed: %s", responseText(clean))
	}

	if err := writeFTPCommand(conn, "SITE "+siteArgs); err != nil {
		return nil, err
	}
	code, lines, err = readFTPResponse(reader)
	if err != nil {
		return nil, err
	}
	_ = writeFTPCommand(conn, "QUIT")
	clean := responseLines(lines)
	if code >= 400 {
		return clean, errors.New(responseText(clean))
	}
	return clean, nil
}

func readFTPResponse(r *bufio.Reader) (int, []string, error) {
	line, err := readFTPLine(r)
	if err != nil {
		return 0, nil, err
	}
	if len(line) < 3 {
		return 0, []string{line}, fmt.Errorf("short FTP response: %s", line)
	}
	code, err := strconv.Atoi(line[:3])
	if err != nil {
		return 0, []string{line}, err
	}
	lines := []string{line}
	if len(line) > 3 && line[3] == '-' {
		endPrefix := line[:3] + " "
		for {
			next, err := readFTPLine(r)
			if err != nil {
				return code, lines, err
			}
			lines = append(lines, next)
			if strings.HasPrefix(next, endPrefix) {
				break
			}
		}
	}
	return code, lines, nil
}

func readFTPLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func writeFTPCommand(conn net.Conn, command string) error {
	_, err := fmt.Fprintf(conn, "%s\r\n", command)
	return err
}

func responseText(lines []string) string {
	return strings.Join(lines, " | ")
}

func responseLines(lines []string) []string {
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if len(line) >= 4 && isFTPCodePrefix(line) {
			line = strings.TrimSpace(line[4:])
		}
		if line != "" {
			parts = append(parts, line)
		}
	}
	return parts
}

func isFTPCodePrefix(line string) bool {
	if len(line) < 4 {
		return false
	}
	for i := 0; i < 3; i++ {
		if line[i] < '0' || line[i] > '9' {
			return false
		}
	}
	return line[3] == ' ' || line[3] == '-'
}

func normalizeSiteArgs(args string) string {
	fields := strings.Fields(strings.TrimSpace(args))
	if len(fields) == 0 {
		return ""
	}
	fields[0] = strings.ToUpper(fields[0])
	return strings.Join(fields, " ")
}

func (p *Plugin) channelAllowed(evt *event.Event) bool {
	if len(p.channels) == 0 {
		return true
	}
	channel := strings.TrimSpace(evt.Data["channel"])
	for _, allowed := range p.channels {
		if strings.EqualFold(strings.TrimSpace(allowed), channel) {
			return true
		}
	}
	return false
}

func (p *Plugin) canStaff(evt *event.Event) bool {
	if evt.StaffDenied {
		return false
	}
	channel := strings.ToLower(strings.TrimSpace(evt.Data["channel"]))
	for _, ch := range p.staffChannels {
		if strings.EqualFold(strings.TrimSpace(ch), channel) {
			return true
		}
	}
	host := strings.ToLower(strings.TrimSpace(evt.Data["host"]))
	for _, pattern := range p.staffHosts {
		if wildcardMatch(strings.ToLower(strings.TrimSpace(pattern)), host) {
			return true
		}
	}
	return false
}

func wildcardMatch(pattern, value string) bool {
	if pattern == "" || value == "" {
		return false
	}
	if ok, _ := filepath.Match(pattern, value); ok {
		return true
	}
	return pattern == value
}

func (p *Plugin) commandResponse(evt *event.Event, command string, lines []string) []plugin.Output {
	commandFields := strings.Fields(command)
	if len(commandFields) > 0 && strings.EqualFold(commandFields[0], "REQTOP") {
		if out := p.reqTopResponse(evt, lines); len(out) > 0 {
			return out
		}
	}
	if len(lines) <= 1 {
		response := responseText(lines)
		vars := map[string]string{"command": command, "response": response, "line": response, "user": evt.User, "channel": evt.Data["channel"]}
		return p.reply(evt, p.render("REQUESTCMD_OK", vars, "REQUEST: "+response))
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		vars := map[string]string{
			"command":  command,
			"response": responseText(lines),
			"line":     line,
			"user":     evt.User,
			"channel":  evt.Data["channel"],
		}
		if i == 0 {
			out = append(out, p.render("REQUESTCMD_OK", vars, "REQUEST: "+line))
			continue
		}
		out = append(out, p.render("REQUESTCMD_LINE", vars, "REQUEST: "+line))
	}
	return p.replies(evt, out...)
}

func (p *Plugin) reqTopResponse(evt *event.Event, lines []string) []plugin.Output {
	clean := responseLines(lines)
	entries := make([]reqTopEntry, 0, len(clean))
	for _, line := range clean {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(strings.ToLower(line), "no filled request stats") {
			return p.reply(evt, p.render("REQTOPCMD_EMPTY", map[string]string{
				"response": line,
				"user":     evt.User,
				"channel":  evt.Data["channel"],
			}, "REQTOP: No filled requests recorded yet."))
		}
		match := reqTopEntryRE.FindStringSubmatch(line)
		if len(match) == 0 {
			continue
		}
		rank, _ := strconv.Atoi(match[1])
		fills, _ := strconv.Atoi(match[3])
		entries = append(entries, reqTopEntry{
			Rank:  fmt.Sprintf("%02d", rank),
			User:  strings.TrimSpace(match[2]),
			Fills: fills,
		})
	}
	if len(entries) == 0 {
		return nil
	}

	total := 0
	for _, entry := range entries {
		total += entry.Fills
	}
	out := make([]string, 0, len(entries)+2)
	out = append(out, p.render("REQTOPCMD_HEADER", map[string]string{
		"count":    strconv.Itoa(len(entries)),
		"users":    strconv.Itoa(len(entries)),
		"response": responseText(clean),
		"user":     evt.User,
		"channel":  evt.Data["channel"],
	}, fmt.Sprintf("REQTOP FILLERS: [ %d Users ]", len(entries))))
	for _, entry := range entries {
		out = append(out, p.render("REQTOPCMD_ENTRY", map[string]string{
			"rank":    entry.Rank,
			"user":    entry.User,
			"fills":   strconv.Itoa(entry.Fills),
			"fill":    strconv.Itoa(entry.Fills),
			"channel": evt.Data["channel"],
		}, fmt.Sprintf("[%s] %s - (%d Fills)", entry.Rank, entry.User, entry.Fills)))
	}
	out = append(out, p.render("REQTOPCMD_TOTAL", map[string]string{
		"fills":   strconv.Itoa(total),
		"fill":    strconv.Itoa(total),
		"channel": evt.Data["channel"],
	}, fmt.Sprintf("TOTAL REQUEST FILLS: ( %d Fills )", total)))
	return p.replies(evt, out...)
}

func (p *Plugin) replies(evt *event.Event, lines ...string) []plugin.Output {
	target := strings.TrimSpace(evt.Data["channel"])
	noticeReply := false
	if strings.HasPrefix(p.replyTarget, "#") {
		target = p.replyTarget
	} else if p.replyTarget == "notice" || target == "" {
		target = evt.User
		noticeReply = true
	}
	out := make([]plugin.Output, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, plugin.Output{Type: "COMMAND", Target: target, Notice: noticeReply, Text: line})
	}
	return out
}

func (p *Plugin) reply(evt *event.Event, text string) []plugin.Output {
	return p.replies(evt, text)
}

func (p *Plugin) render(key string, vars map[string]string, fallback string) string {
	if p.theme != nil {
		if raw, ok := p.theme.Announces[key]; ok && raw != "" {
			return tmpl.Render(raw, vars)
		}
	}
	return fallback
}

func configValue(section, flat map[string]interface{}, sectionKey, flatKey string) interface{} {
	raw, _ := configValueOK(section, flat, sectionKey, flatKey)
	return raw
}

func configValueOK(section, flat map[string]interface{}, sectionKey, flatKey string) (interface{}, bool) {
	if raw, ok := section[sectionKey]; ok {
		return raw, true
	}
	raw, ok := flat[flatKey]
	return raw, ok
}

func stringConfig(section, flat map[string]interface{}, sectionKey, flatKey string) (string, bool) {
	raw, ok := configValueOK(section, flat, sectionKey, flatKey)
	if !ok {
		return "", false
	}
	s, ok := raw.(string)
	return s, ok
}

func intConfig(raw interface{}, fallback int) int {
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func boolConfig(raw interface{}) (bool, bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "yes", "1", "on":
			return true, true
		case "false", "no", "0", "off":
			return false, true
		}
	}
	return false, false
}
