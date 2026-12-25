package request

import (
	"testing"
	"weaveftpd/sitebot/internal/event"
)

func TestRequestReminder(t *testing.T) {
	p := New()
	var sent []string
	p.SetAutoSender(func(ch, msg string) error {
		if ch != "#chat" {
			t.Fatal(ch)
		}
		sent = append(sent, msg)
		return nil
	})
	cfg := map[string]any{"auto_enabled": true, "auto_channel": "#staff", "channels": []any{"#chat"}, "auto_interval_hours": 12, "auto_lead_minutes": 30}
	config := map[string]any{"request": cfg}
	if p.Initialize(config) == nil {
		p.Close()
		t.Fatal("disallowed channel")
	}
	cfg["auto_channel"] = "#chat"
	if err := p.Initialize(config); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.stop == nil {
		t.Fatal("timer not enabled")
	}
	e := &event.Event{Data: map[string]string{"channel": "#chat"}}
	p.sendOpen(e, []string{"There are currently no more requests."})
	p.sendOpen(e, []string{"FTP error", "detail", "detail"})
	if len(sent) != 0 {
		t.Fatal(sent)
	}
	p.sendOpen(e, []string{"Current Requests on Test:", "[ 1:] Title created by alice", "If you fill a request, please do site reqfilled <number or name>"})
	if len(sent) != 3 {
		t.Fatal(sent)
	}
}
