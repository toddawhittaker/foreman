package schedule

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
)

// SPEC 7.12: these pin down that the schedule's state follows what was
// decided last, whatever question to the game was in flight meanwhile.

// turnOff saves the schedule turned off.
func (x *rig) turnOff() {
	x.t.Helper()
	off := *nightly(1)
	off.Enabled = false
	if err := x.s.Set(x.ctx, off); err != nil {
		x.t.Fatal(err)
	}
}

// wantNothingUnderWay fails unless the schedule is off with nothing under
// way and no restart was asked for.
func (x *rig) wantNothingUnderWay() {
	x.t.Helper()
	if st := x.s.State(); st.Phase != PhaseNone || st.WorldID != "" || !st.Next.IsZero() {
		x.t.Errorf("state = %+v, want nothing under way and nothing next", st)
	}
	if r, _ := x.g.count(); r != 0 {
		x.t.Errorf("%d restarts, want none once the schedule is off", r)
	}
}

// Turning the schedule off while the game is asked who is online ends the
// wait: an empty answer that arrives after does not begin a countdown.
func TestTurningOffWhileAskingWhoIsOnlineStartsNoCountdown(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.g.set(func(f *fakeGame) { f.onPlayers = x.turnOff })
	x.stepAt(at(4, 0))
	x.wantNothingUnderWay()
}

// The same for a wait under way: the next look's empty answer, arriving
// after the schedule was turned off, begins nothing.
func TestTurningOffDuringALaterLookStartsNoCountdown(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.g.setPlayers("alice")
	x.stepAt(at(4, 0))
	x.g.set(func(f *fakeGame) {
		f.players = nil
		f.onPlayers = x.turnOff
	})
	x.stepAt(at(4, 10))
	x.wantNothingUnderWay()
}

// Turning the schedule off while the active world is looked up begins no
// wait for it.
func TestTurningOffWhileFindingTheActiveWorldBeginsNoWait(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.g.setPlayers("alice")
	x.onActive = x.turnOff
	x.stepAt(at(4, 0))
	x.wantNothingUnderWay()
}

// A countdown already running when the schedule is turned off carries on;
// if a player joins and it is cancelled, the wait does not begin again.
func TestAJoinAfterTurningOffEndsTheDay(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.stepAt(at(4, 0))
	x.g.waitEntered(t)
	x.turnOff()
	x.g.setPlayers("bob")
	x.stepAt(at(4, 0).Add(20 * time.Second))
	x.waitPhase(PhaseNone)
	if _, c := x.g.count(); c != 1 {
		t.Errorf("cancels = %d, want the countdown cancelled for bob", c)
	}
	x.stepAt(at(4, 10))
	if st := x.s.State(); st.Phase != PhaseNone {
		t.Errorf("state = %+v, want nothing under way", st)
	}
	if r, _ := x.g.count(); r != 1 {
		t.Errorf("restarts = %d, want no second countdown once off", r)
	}
}

// The wait limit is enforced on the answer, not only before the question:
// players kept the restart waiting until 05:00, and the empty answer that
// arrives after it does not restart the game.
func TestAnEmptyAnswerAfterTheLimitSkips(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.g.setPlayers("alice")
	x.stepAt(at(4, 0))
	x.g.set(func(f *fakeGame) {
		f.players = nil
		f.onPlayers = func() { x.clock.set(at(5, 0).Add(time.Second)) }
	})
	x.stepAt(at(4, 59).Add(59 * time.Second))
	st := x.s.State()
	if st.Phase != PhaseSkipped || st.Reason != SkipPlayers {
		t.Errorf("state = %+v, want skipped for players", st)
	}
	if r, _ := x.g.count(); r != 0 {
		t.Errorf("%d restarts after the limit, want none", r)
	}
}

// A loop that wakes a minute past the limit, short of a missed wake, finds
// the wait over: the limit was reached with players still on.
func TestAWaitWokenJustPastItsLimitSkips(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.g.setPlayers("alice")
	x.stepAt(at(4, 0))
	x.g.setPlayers()
	x.stepAt(at(5, 1))
	if st := x.s.State(); st.Phase != PhaseSkipped || st.Reason != SkipPlayers {
		t.Errorf("state = %+v, want skipped for players", st)
	}
	if r, _ := x.g.count(); r != 0 {
		t.Errorf("%d restarts after the limit, want none", r)
	}
}

// SPEC 7.12: the game itself calls the stop off when someone is online as
// the warning ends, after the schedule's last look. The schedule waits
// again, as for a join it saw, and does not take it for an admin's cancel.
func TestAJoinAtTheEndOfTheWarningWaitsAgain(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	x.stepAt(at(4, 0))
	x.g.waitEntered(t)
	x.g.finish(&game.StopJoinedError{Player: "carol"})
	st := x.waitPhase(PhaseWaiting)
	if st.Joined != "carol" || !st.Until.Equal(at(5, 0)) {
		t.Errorf("state = %+v, want waiting until 05:00 after carol joined", st)
	}
	if len(x.emits.all()) != 0 {
		t.Error("an event was sent for a restart called off for a player")
	}
}

// gatedStore holds the first save after it is written until release
// closes, the way a request can pause between its write and the rest.
type gatedStore struct {
	*store.Store
	once    sync.Once
	written chan struct{}
	release chan struct{}
}

func (g *gatedStore) SetRestartSchedule(ctx context.Context, r store.RestartSchedule, now time.Time) error {
	err := g.Store.SetRestartSchedule(ctx, r, now)
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.written)
		<-g.release
	}
	return err
}

// Two admins save at once: the schedule that runs is the one saved last,
// the same as the database's.
func TestConcurrentSavesLeaveTheRunningScheduleAsSaved(t *testing.T) {
	x := newRig(t, at(3, 0), nil)
	gs := &gatedStore{Store: x.st, written: make(chan struct{}), release: make(chan struct{})}
	s, err := New(x.ctx, Config{Game: x.g, Store: gs, Now: x.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Active: func(context.Context) (string, string, bool, error) { return "w1", "Family base", true, nil }})
	if err != nil {
		t.Fatal(err)
	}
	on, off := *nightly(1), *nightly(1)
	off.Enabled = false
	first := make(chan error, 1)
	go func() { first <- s.Set(x.ctx, on) }()
	<-gs.written
	second := make(chan error, 1)
	go func() { second <- s.Set(x.ctx, off) }()
	// Without the saves taken in turn, the second ends at once; with them
	// it waits for the first. Either way the first then goes on.
	select {
	case err := <-second:
		second <- err
	case <-time.After(100 * time.Millisecond):
	}
	close(gs.release)
	for _, ch := range []chan error{first, second} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	saved, _, err := x.st.RestartSchedule(x.ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Settings()
	if got != saved {
		t.Errorf("running schedule %+v, saved %+v; want the same", got, saved)
	}
	if next := s.State().Next; next.IsZero() != !saved.Enabled {
		t.Errorf("next = %v with the saved schedule enabled %v", next, saved.Enabled)
	}
}
