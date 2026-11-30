package game

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/fakegame"
)

// A stop asked while a start is in progress ends with the game stopped,
// whichever of the two reaches the world first, and the start reports that
// it was stopped: the admin's latest wish to have no game running is never
// lost (SPEC 7.6, 7.7, 8.7).

// stopKind is a graceful stop or a forced one.
type stopKind struct {
	name string
	stop func(r *rig, id string) error
	// startErr reports whether err is what the start returns when this
	// stop ended it.
	startErr func(err error) bool
}

var stopKinds = []stopKind{
	{"stop", func(r *rig, id string) error {
		return r.c.Stop(context.Background(), id, admin, StopOptions{})
	}, func(err error) bool {
		se, ok := errors.AsType[*StartError](err)
		return ok && se.Kind == StartStopAsked
	}},
	{"force stop", func(r *rig, id string) error {
		return r.c.ForceStop(context.Background(), id, admin)
	}, func(err error) bool { return errors.Is(err, ErrCancelled) }},
}

// startInBackground starts world id and returns where its result arrives.
func startInBackground(r *rig, id string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- r.c.Start(context.Background(), id, admin, StartOptions{}) }()
	return done
}

// The stop reaches the world first: the start has been asked but has not
// yet taken the world's lock. The start never runs a game.
func TestStopAskedBeforeTheStartActsWins(t *testing.T) {
	for _, k := range stopKinds {
		t.Run(k.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Stop first")
			asked := make(chan struct{})
			// The start waits here until something ends it, so the stop
			// is sure to come first.
			r.c.afterStartAsked = func(ctx context.Context) {
				close(asked)
				<-ctx.Done()
			}
			result := startInBackground(r, id)
			select {
			case <-asked:
			case err := <-result:
				t.Fatalf("the start returned %v without being asked", err)
			}
			if err := k.stop(r, id); err != nil {
				t.Fatalf("%s = %v, want nil: it ended the start", k.name, err)
			}
			err := <-result
			if !k.startErr(err) {
				t.Errorf("start = %v, want it to say the %s ended it", err, k.name)
			}
			if n := len(r.calls("POST /containers/create")); n != 0 {
				t.Errorf("%d containers created for a start the %s ended", n, k.name)
			}
			if st := r.waitState(id, StateStopped); st.State != StateStopped {
				t.Errorf("state %s", st.State)
			}
		})
	}
}

// The start reaches the world first and its game is loading: the stop
// ends the start and stops the game, without a save, since the game is not
// in game (SPEC 8.7).
func TestStopAskedWhileTheGameLoadsWins(t *testing.T) {
	for _, k := range stopKinds {
		t.Run(k.name, func(t *testing.T) {
			r := newRig(t, rigOptions{fake: fakegame.Config{LoadDelay: time.Minute}})
			id := r.newWorld("Start first")
			result := startInBackground(r, id)
			// The start has taken in the run Docker started and waits for
			// the game to load.
			eventually(t, func() bool {
				st := r.c.Status(id)
				return st.Operation != nil && !st.Operation.Done && st.State == StateStarting && r.c.ContainerUp(id)
			}, "the game to be loading")
			if err := k.stop(r, id); err != nil {
				t.Fatalf("%s = %v, want nil", k.name, err)
			}
			err := <-result
			if !k.startErr(err) {
				t.Errorf("start = %v, want it to say the %s ended it", err, k.name)
			}
			if s := r.containerStatus(id); s != "exited" {
				t.Errorf("container %s after the %s, want exited", s, k.name)
			}
			if slices.Contains(r.commands(id), "/server-save") {
				t.Error("saved a game that was not in game")
			}
			st := r.waitState(id, StateStopped)
			if !st.LastCrash.IsZero() {
				t.Error("the stop was counted as a crash")
			}
		})
	}
}

// A stop asked while a start is in progress is audited once, after the
// start it ended (SPEC 12.9).
func TestStopThatEndsAStartIsAuditedOnce(t *testing.T) {
	r := newRig(t, rigOptions{fake: fakegame.Config{LoadDelay: time.Minute}})
	id := r.newWorld("Audited")
	result := startInBackground(r, id)
	eventually(t, func() bool { return r.c.Status(id).State == StateStarting && r.c.ContainerUp(id) },
		"the game to be loading")
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Error("the start succeeded although the stop ended it")
	}
	if a := r.actions(); !slices.Equal(a, []string{AuditStart, AuditStop}) {
		t.Errorf("audit %v, want start then stop", a)
	}
}

// containerStatus is Docker's status of world id's container, or "" when
// it has none.
func (r *rig) containerStatus(id string) string {
	for _, cs := range r.game.State().Containers {
		if cs.Name == ContainerName(id) {
			return cs.Status
		}
	}
	return ""
}
