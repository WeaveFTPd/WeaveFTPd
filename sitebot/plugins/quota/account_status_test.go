package quota

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"weaveftpd/sitebot/internal/event"
)

func TestAccountStatusResume(t *testing.T) {
	p := New()
	dir := t.TempDir()
	p.usersDir, p.byeDir, p.stateFile = dir, dir, filepath.Join(dir, "state.yml")
	p.trialDaysDefault = 7
	for file, data := range map[string]string{"test": "FLAGS 3\nGROUP iND 0\n", "test.bye": "Reason: Trial Failure\n"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := p.ensureStateUserLocked("test")
	for reason, want := range map[string]string{"": statusTrial, "Weekly Quota Failure": statusQuota, "manual:trial": statusTrial, "manual:quota": statusQuota} {
		*state = trackedUser{Status: statusDisabled, DisabledReason: reason, TrialStartUnix: 10}
		evt := &event.Event{Type: event.EventUserChange, Data: map[string]string{"action": "ENABLE", "target_type": "user", "target": "test"}}
		if _, err := p.OnEvent(evt); err != nil || state.Status != want {
			t.Fatal(reason, state, err)
		}
		if reason == "" && (state.DaysRemaining != 7 || state.TrialStartUnix < time.Now().Unix()-10) {
			t.Fatal(state)
		}
		if reason == "manual:trial" && state.TrialStartUnix != 10 {
			t.Fatal(state)
		}
	}
}
