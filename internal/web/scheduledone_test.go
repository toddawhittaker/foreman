package web

import (
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/schedule"
)

// A scheduled restart that ran says so on the Server page as a Done message,
// once, until another operation or a newer result takes the card
// (SPEC 7.12, DESIGN 8.15).
func TestScheduledRestartDoneToast(t *testing.T) {
	restarted := func(edit func(*ServerPage)) ServerPage {
		return serverCase(game.StateRunning, func(p *ServerPage) {
			p.Schedule = schedule.State{Next: scheduleNow.Add(24 * time.Hour), Phase: schedule.PhaseRestarted, WorldID: "base", RestartedAt: scheduleNow}
			edit(p)
		})
	}
	p := restarted(func(*ServerPage) {})
	ts := p.ResultToasts()
	if len(ts) != 1 || ts[0].Error || !strings.HasPrefix(english(ts[0].Text), "Restarted on schedule. Finished at ") || ts[0].Key != resultKey("scheduled", scheduleNow) {
		t.Fatalf("toasts = %+v, want one Done message for the scheduled restart", ts)
	}
	p.Toasted = map[string]toastMark{ts[0].Key: {}}
	if ts := p.ResultToasts(); len(ts) != 0 {
		t.Errorf("a page that showed it shows it again: %+v", ts)
	}

	for name, edit := range map[string]func(*ServerPage){
		"another world":  func(p *ServerPage) { p.Schedule.WorldID = "other" },
		"a newer result": func(p *ServerPage) { p.Result, p.HaveResult = actionResult{Action: actionSnapshot, At: scheduleNow.Add(time.Minute)}, true },
		"an operation":   func(p *ServerPage) { p.Status.Operation = &game.Operation{Action: game.AuditStop} },
		"no restart":     func(p *ServerPage) { p.Schedule.Phase = schedule.PhaseNone },
	} {
		for _, toast := range restarted(edit).ResultToasts() {
			if strings.Contains(english(toast.Text), "Restarted on schedule") {
				t.Errorf("%s: the Done message shows: %+v", name, toast)
			}
		}
	}
}
