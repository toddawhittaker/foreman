package web

import (
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 7.6, 17.9, DESIGN 7.3: a Stop asked while a start runs wins, and the
// start says it was stopped. The admin chose that, so the page reads it as a
// note under its own heading, never as a failed start, and the Stop's own
// success is said as done.
func TestStopDuringStartReadsAsANote(t *testing.T) {
	stopped := &game.StartError{Kind: game.StartStopAsked}
	startOp := &game.Operation{Action: game.AuditStart, Done: true, Error: stopped.Error(), Err: stopped, Steps: []game.Step{
		{Name: game.StepCheck, State: game.StepDone}, {Name: game.StepLoad, State: game.StepFailed},
	}}
	wantNote := func(t *testing.T, html string) {
		t.Helper()
		if strings.Contains(html, "message--error") || strings.Contains(html, "Error:") {
			t.Errorf("the stopped start reads as an error:\n%s", html)
		}
		if !strings.Contains(html, "message--note") || !strings.Contains(html, "<strong>Note:</strong> The start ended because a stop was asked") {
			t.Errorf("the stopped start is not a note:\n%s", html)
		}
		if strings.Contains(html, "The start failed") {
			t.Errorf("the stopped start is headed as failed:\n%s", html)
		}
	}

	t.Run("while the start's operation shows", func(t *testing.T) {
		p := serverCase(game.StateStopping, func(p *ServerPage) {
			p.Status.Operation = startOp
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: stopped, At: scheduleNow}, true
		})
		html := controlHTML(t, p)
		wantNote(t, html)
		if !strings.Contains(html, `<h2 class="op-heading">The start was stopped</h2>`) {
			t.Errorf("the step list is not headed as a stopped start:\n%s", html)
		}
		if strings.Contains(html, "step-state--failed") || !strings.Contains(html, `">Stopped</span> <span class="step-name">Wait for the game to load`) {
			t.Errorf("the step the stop ended reads as failed:\n%s", html)
		}
	})

	t.Run("after the stop", func(t *testing.T) {
		stopAt := scheduleNow.Add(3 * time.Second)
		p := serverCase(game.StateStopped, func(p *ServerPage) {
			p.Status.Operation = &game.Operation{Action: game.AuditStop, Done: true, Steps: []game.Step{{Name: game.StepStopContainer, State: game.StepDone}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: stopped, At: scheduleNow}, true
			p.Others = []actionResult{{Action: game.AuditStop, At: stopAt}}
		})
		wantNote(t, controlHTML(t, p))
		toasts := p.resultToasts()
		if len(toasts) != 1 || toasts[0].Error || !strings.Contains(inEnglish(toasts[0].Text), "The server is stopped.") {
			t.Fatalf("the stop's success is not said as done: %+v", toasts)
		}
		if toasts[0].Key != resultKey("done", stopAt) {
			t.Errorf("the done toast is keyed %q, not by the stop's result", toasts[0].Key)
		}
		said := inEnglish(resultAnnouncement(p))
		if strings.Contains(said, "Error") || !strings.Contains(said, "Note: The start ended") || !strings.Contains(said, "The server is stopped.") {
			t.Errorf("the page reads out %q", said)
		}
	})

	t.Run("a stop that failed is not done", func(t *testing.T) {
		p := serverCase(game.StateRunning, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: stopped, At: scheduleNow}, true
			p.Others = []actionResult{{Action: game.AuditStop, Err: game.ErrRCONUnreachable, At: scheduleNow.Add(time.Second)}}
		})
		if d := p.Done(); !d.IsZero() {
			t.Errorf("a failed stop is said as done: %q", inEnglish(d))
		}
	})
}
