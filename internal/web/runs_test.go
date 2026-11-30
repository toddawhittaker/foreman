package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

func precheckErr() error {
	return &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Text: "The save is from a newer game."}}}}
}

func waitRuns(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 300 && !ok(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !ok() {
		t.Fatal("timed out waiting for the actions to end")
	}
}

// wantResultOrWait runs the admin's own action rounds times, each started by
// start, and has several readers load path, the page the action sent the
// admin to, until it shows the result. Each load must show the result or
// reload its activity block until it can: an action that ends between
// reading its result and reading whether it runs must not leave a page with
// neither, which then never recovers (SPEC 17.9).
func wantResultOrWait(t *testing.T, g *gameRig, rounds int, path string, start func(round int)) {
	t.Helper()
	head := http.Header{"Cookie": {g.cookie.String()}}
	for i := range rounds {
		start(i)
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					page := g.do(http.MethodGet, path, nil, head).body
					// The result is a box, or a toast when it is a success
					// the page has no more to say about.
					if strings.Contains(page, `id="world-result"`) || strings.Contains(page, `data-drop="result"`) {
						return
					}
					if !strings.Contains(page, `hx-trigger="every`) {
						t.Errorf("round %d: the page shows no result and does not wait for one:\n%s", i, page)
						return
					}
				}
				t.Errorf("round %d: the result never showed", i)
			})
		}
		wg.Wait()
		if t.Failed() {
			return
		}
	}
}

// A world's page keeps reloading while an action runs on it, and the result
// is stored in the same step that ends the run, so the page never sees a
// moment with neither.
func TestInFlightEndsWithTheResultStored(t *testing.T) {
	g := newGameRuns()
	defer g.close()
	if g.inFlight("w") {
		t.Fatal("an action in flight before any ran")
	}
	release := make(chan struct{})
	g.runOn([]string{"w"}, true, func(context.Context) actionResult {
		<-release
		return actionResult{Action: game.AuditUpdate}
	})
	if !g.inFlight("w") || g.inFlight("other") {
		t.Error("the running action is not in flight on its own world only")
	}
	close(release)
	waitRuns(t, func() bool { return !g.inFlight("w") })
	if res, ok := g.result("w"); !ok || res.Action != game.AuditUpdate {
		t.Errorf("result %+v, %v after the action left flight", res, ok)
	}
}

// An image download holds no world lock, so a start asked for during
// it is the world's result, not an aside.
func TestStartDuringDownloadIsTheResult(t *testing.T) {
	g := newGameRuns()
	defer g.close()
	release := make(chan struct{})
	g.runOn([]string{"w"}, false, func(context.Context) actionResult {
		<-release
		return actionResult{Action: game.AuditImageDownload}
	})
	startErr := precheckErr()
	g.runOn([]string{"w"}, true, func(context.Context) actionResult {
		return actionResult{Action: game.AuditStart, Err: startErr}
	})
	waitRuns(t, func() bool { _, ok := g.result("w"); return ok })
	if res, _ := g.result("w"); res.Action != game.AuditStart || !errors.Is(res.Err, startErr) {
		t.Errorf("result %+v", res)
	}
	close(release)
	waitRuns(t, func() bool { return len(g.others("w")) == 1 })
	if res, _ := g.result("w"); res.Action != game.AuditStart {
		t.Errorf("the download replaced the start's result: %+v", res)
	}
}

// A download asked for while a start runs, and one that finishes after
// it, never hide the start's result.
func TestDownloadNeverHidesAnActionsResult(t *testing.T) {
	g := newGameRuns()
	defer g.close()
	release := make(chan struct{})
	g.runOn([]string{"w"}, true, func(context.Context) actionResult {
		<-release
		return actionResult{Action: game.AuditStart, Err: game.ErrStartFailed}
	})
	g.runOn([]string{"w"}, false, func(context.Context) actionResult {
		return actionResult{Action: game.AuditImageDownload}
	})
	waitRuns(t, func() bool { return len(g.others("w")) == 1 })
	close(release)
	waitRuns(t, func() bool { _, ok := g.result("w"); return ok })
	if res, _ := g.result("w"); res.Action != game.AuditStart {
		t.Errorf("result %+v", res)
	}

	// Alone, a download's result is the world's result.
	g.runOn([]string{"w"}, false, func(context.Context) actionResult {
		return actionResult{Action: game.AuditImageDownload}
	})
	waitRuns(t, func() bool { res, ok := g.result("w"); return ok && res.Action == game.AuditImageDownload })
	if len(g.others("w")) != 0 {
		t.Errorf("asides %+v", g.others("w"))
	}
}

// A refusal by the pre-start check is a normal refusal wherever it lands:
// it is worded, and it is not a server error to log.
func TestPrecheckErrorIsNeverAServerError(t *testing.T) {
	err := precheckErr()
	if status, _ := gameErrorText(err); status != http.StatusConflict {
		t.Errorf("status %d", status)
	}
	got := english(failureText(err))
	if strings.Contains(got, "could not finish") || !strings.Contains(got, "The save is from a newer game.") {
		t.Errorf("worded as %q", got)
	}
	p := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Others = []actionResult{{Action: game.AuditStart, Err: err}}
	})
	if e := p.OtherErrors(); len(e) != 1 || strings.Contains(english(e[0]), "could not finish") {
		t.Errorf("other errors %q", e)
	}
}
