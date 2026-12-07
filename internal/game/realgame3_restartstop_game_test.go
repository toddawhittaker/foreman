//go:build game

package game

// A graceful stop asked while a restart's start step runs wins (SPEC 7.6),
// against the real game: the stop goes ahead instead of being refused as
// busy, the restart says the stop ended it, and the game it was starting
// ends stopped, not crashed. The game runs in a sidecar's network that
// publishes no port, so the test needs none of the host's ports. Run by
// `make test-game`, never by `make verify`.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRealGameStopDuringRestartStartWins(t *testing.T) {
	forEachSidecarTag(t, func(t *testing.T, e *gameEnv, tag, fixture, version string) {
		if tag != "2.1" {
			t.Skip("the check is planned on 2.1.24")
		}
		ctx := context.Background()
		l := newSidecarLab(t, e, tag, version)
		l.startSidecar(t, false)
		c, _ := l.controller(t)
		id := e.newWorld(t, tag, version, "rsw", fixture, map[string]time.Duration{"main.zip": time.Hour})

		if err := c.Start(ctx, id, admin, StartOptions{}); err != nil {
			t.Fatalf("start: %v\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
		}
		waitState(t, c, id, StateRunning, time.Minute)
		first := e.inspect(t, id).ID

		restarted := make(chan error, 1)
		go func() { restarted <- c.Restart(ctx, id, admin, StopOptions{}, StartOptions{}) }()
		// The restart's own stop is done and its new game is on its way up.
		waitFor(t, 2*time.Minute, "the restart's start step", func() bool {
			op := c.Status(id).Operation
			if op == nil || op.Action != AuditRestart || op.Done {
				return false
			}
			s := stepState(op, StepStartContainer)
			return s == StepProgress || s == StepDone
		})
		if err := c.Stop(ctx, id, admin, StopOptions{}); err != nil {
			t.Fatalf("stop during the restart's start step = %v, want nil\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
		}
		select {
		case err := <-restarted:
			if se, ok := errors.AsType[*StartError](err); !ok || se.Kind != StartStopAsked {
				t.Errorf("restart = %v, want it to say the stop ended it", err)
			}
		case <-time.After(3 * time.Minute):
			t.Fatal("the restart did not end after the stop")
		}
		st := waitState(t, c, id, StateStopped, 2*time.Minute)
		if !st.LastCrash.IsZero() {
			t.Errorf("the stop was counted as a crash: %+v", st)
		}
		cont := e.inspect(t, id)
		if cont.ID == first {
			t.Error("the restart made no new container before the stop")
		}
		if cont.State.Running {
			t.Errorf("the restart's game still runs after the stop: %+v", cont.State)
		}
	})
}
