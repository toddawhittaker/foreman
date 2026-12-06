package schedule

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// storedSkip is the skipped restart the store holds.
func (x *rig) storedSkip() time.Time {
	x.t.Helper()
	r, _, err := x.st.RestartSchedule(x.ctx)
	if err != nil {
		x.t.Fatal(err)
	}
	return r.SkipAt
}

// SPEC 7.12: a day left out is not restarted, and the next restart is the
// next day ticked. 12 November 2026 is a Thursday.
func TestADayLeftOutIsSkipped(t *testing.T) {
	r := nightly(1)
	r.Days = days(time.Friday)
	x := newRig(t, at(3, 0), r)
	if got := x.s.State().Next; !got.Equal(at(4, 0).AddDate(0, 0, 1)) {
		t.Fatalf("next = %v, want Friday 04:00", got)
	}
	x.stepAt(at(4, 0))
	if n, _ := x.g.count(); n != 0 || x.s.State().Phase != PhaseNone {
		t.Fatal("restarted on a day left out")
	}
	x.stepAt(at(4, 0).AddDate(0, 0, 1))
	if x.s.State().Phase != PhaseCountdown {
		t.Fatal("did not restart on the day ticked")
	}
	x.g.waitEntered(t)
	x.g.finish(nil)
	if st := x.waitPhase(PhaseRestarted); !st.Next.Equal(at(4, 0).AddDate(0, 0, 8)) {
		t.Errorf("next = %v, want the Friday a week on", st.Next)
	}
}

// SPEC 7.12: a skip skips the next restart and only that one, then clears
// itself.
func TestSkipNextSkipsExactlyOne(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	due, changed, err := x.s.SkipNext(x.ctx)
	if err != nil || !changed || !due.Equal(at(4, 0)) {
		t.Fatalf("SkipNext = %v, %v, %v; want 04:00 today", due, changed, err)
	}
	if st := x.s.State(); !st.SkipNext.Equal(at(4, 0)) || !st.Next.Equal(at(4, 0).AddDate(0, 0, 1)) {
		t.Fatalf("state = %+v, want today skipped, tomorrow next", st)
	}
	if !x.storedSkip().Equal(at(4, 0)) {
		t.Error("the skip was not stored")
	}
	// A second press changes nothing.
	if again, changed, err := x.s.SkipNext(x.ctx); err != nil || changed || !again.Equal(at(4, 0)) {
		t.Errorf("second SkipNext = %v, %v, %v", again, changed, err)
	}
	x.stepAt(at(4, 0))
	x.stepAt(at(4, 1))
	if n, _ := x.g.count(); n != 0 {
		t.Fatal("the skipped restart ran")
	}
	if st := x.s.State(); st.Phase != PhaseNone || !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0).AddDate(0, 0, 1)) {
		t.Errorf("state = %+v, want no skip and tomorrow next", st)
	}
	if !x.storedSkip().IsZero() {
		t.Error("the skip stayed stored after its time")
	}
	if len(x.emits.all()) != 0 {
		t.Error("a skipped restart sent an event")
	}
	x.stepAt(at(4, 0).AddDate(0, 0, 1))
	if x.s.State().Phase != PhaseCountdown {
		t.Fatal("the restart after the skipped one did not run")
	}
	x.g.waitEntered(t)
	x.g.finish(nil)
	x.waitPhase(PhaseRestarted)
}

// SPEC 7.12: the skip is stored, so it survives a restart of Foreman; one
// whose time passed while Foreman was down is cleared.
func TestSkipSurvivesARestart(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	x.clock.set(at(3, 30))
	x.reload()
	if st := x.s.State(); !st.SkipNext.Equal(at(4, 0)) || !st.Next.Equal(at(4, 0).AddDate(0, 0, 1)) {
		t.Fatalf("after a restart: state = %+v, want today still skipped", st)
	}
	x.stepAt(at(4, 0))
	if n, _ := x.g.count(); n != 0 {
		t.Fatal("the skipped restart ran after Foreman restarted")
	}

	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	// Down past tomorrow's set time: that skip has nothing left to skip.
	x.clock.set(at(5, 0).AddDate(0, 0, 1))
	x.reload()
	if st := x.s.State(); !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0).AddDate(0, 0, 2)) {
		t.Errorf("state = %+v, want no skip and the day after next", st)
	}
	if !x.storedSkip().IsZero() {
		t.Error("a passed skip stayed stored")
	}
}

// SPEC 7.12: a skip can be undone until its restart is due, and the
// restart then runs.
func TestUndoSkip(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	if due, changed, err := x.s.UndoSkip(x.ctx); err != nil || changed || !due.IsZero() {
		t.Errorf("undo with nothing skipped = %v, %v, %v", due, changed, err)
	}
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	x.clock.set(at(3, 59))
	due, changed, err := x.s.UndoSkip(x.ctx)
	if err != nil || !changed || !due.Equal(at(4, 0)) {
		t.Fatalf("UndoSkip = %v, %v, %v", due, changed, err)
	}
	if st := x.s.State(); !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0)) || !x.storedSkip().IsZero() {
		t.Fatalf("state = %+v, want today's restart back", st)
	}
	x.stepAt(at(4, 0))
	if x.s.State().Phase != PhaseCountdown {
		t.Fatal("the restart whose skip was undone did not run")
	}
	x.g.waitEntered(t)
	x.g.finish(nil)
	x.waitPhase(PhaseRestarted)
}

// Once its time has come the skip has done its work: too late to undo, or
// to skip a restart that is due.
func TestSkipAndUndoAreTooLateOnceDue(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	x.clock.set(at(4, 0))
	if _, _, err := x.s.UndoSkip(x.ctx); !errors.Is(err, ErrTooLate) {
		t.Errorf("undo at the set time = %v, want too late", err)
	}
	y := newRig(t, at(3, 0), nightly(1))
	y.clock.set(at(4, 0))
	if _, _, err := y.s.SkipNext(y.ctx); !errors.Is(err, ErrTooLate) {
		t.Errorf("skip at the set time = %v, want too late", err)
	}
}

// SPEC 7.12: saving the schedule clears the skip, and an off schedule has
// nothing to skip.
func TestSaveClearsTheSkip(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	if err := x.s.Set(x.ctx, *nightly(2)); err != nil {
		t.Fatal(err)
	}
	if st := x.s.State(); !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0)) || !x.storedSkip().IsZero() {
		t.Errorf("state = %+v after a save, want no skip", st)
	}
	off := *nightly(1)
	off.Enabled = false
	if err := x.s.Set(x.ctx, off); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x.s.SkipNext(x.ctx); !errors.Is(err, ErrNoRestart) {
		t.Errorf("skip while off = %v, want no restart", err)
	}
	if _, _, err := newRig(t, at(3, 0), nil).s.SkipNext(x.ctx); !errors.Is(err, ErrNoRestart) {
		t.Errorf("skip with no schedule = %v, want no restart", err)
	}
}

// A schedule on chosen days skips to the next of them, not the next day.
func TestSkipOnChosenDays(t *testing.T) {
	r := nightly(1)
	r.Days = days(time.Monday, time.Thursday)
	x := newRig(t, at(3, 0), r)
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	// Thursday skipped; then Monday 16 November.
	if st := x.s.State(); !st.SkipNext.Equal(at(4, 0)) || !st.Next.Equal(time.Date(2026, 11, 16, 4, 0, 0, 0, time.UTC)) {
		t.Errorf("state = %+v", st)
	}
}

// SPEC 7.12: a skipped time does nothing at all, even one the loop reaches
// more than ten minutes late: no restart, and no "missed" event.
func TestASkippedRestartReachedLateIsNotMissed(t *testing.T) {
	counted := countOutcome(t, telemetry.RestartMissed)
	x := newRig(t, at(3, 0), nightly(1))
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	x.stepAt(at(4, 0).Add(missedAfter + time.Minute))
	if n, _ := x.g.count(); n != 0 || x.s.State().Phase != PhaseNone {
		t.Fatal("the skipped restart ran")
	}
	if got := x.emits.all(); len(got) != 0 {
		t.Errorf("events = %+v, want none for a skipped restart", got)
	}
	counted(0)
	if st := x.s.State(); !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0).AddDate(0, 0, 1)) || !x.storedSkip().IsZero() {
		t.Errorf("state = %+v, want no skip and tomorrow next", st)
	}
}

// skipGate holds the first skip write, or the first clear of one, after it
// is written until release closes, the way a request can pause between its
// write and the rest.
type skipGate struct {
	*store.Store
	clear   bool
	once    sync.Once
	written chan struct{}
	release chan struct{}
}

func (g *skipGate) hold() {
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.written)
		<-g.release
	}
}

func (g *skipGate) SetRestartSkip(ctx context.Context, at time.Time) error {
	err := g.Store.SetRestartSkip(ctx, at)
	if !g.clear {
		g.hold()
	}
	return err
}

func (g *skipGate) ClearRestartSkip(ctx context.Context, at time.Time) error {
	err := g.Store.ClearRestartSkip(ctx, at)
	if g.clear {
		g.hold()
	}
	return err
}

// gated makes the rig's scheduler afresh on a store that holds the first
// skip write (or, with clear, the first clear).
func (x *rig) gated(clear bool) *skipGate {
	x.t.Helper()
	g := &skipGate{Store: x.st, clear: clear, written: make(chan struct{}), release: make(chan struct{})}
	s, err := New(x.ctx, Config{Game: x.g, Store: g, Notifier: x.emits, Now: x.clock.Now,
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Active: func(context.Context) (string, string, bool, error) { return "w1", "Family base", true, nil }})
	if err != nil {
		x.t.Fatal(err)
	}
	x.s = s
	return g
}

// The set time comes while a skip is being stored, and the restart begins:
// the skip is too late, says so, and leaves nothing stored.
func TestSkipNextRacingTheSetTime(t *testing.T) {
	x := newRig(t, at(3, 59), nightly(1))
	g := x.gated(false)
	done := make(chan error, 1)
	go func() { _, _, err := x.s.SkipNext(x.ctx); done <- err }()
	<-g.written
	x.stepAt(at(4, 0))
	close(g.release)
	if err := <-done; !errors.Is(err, ErrTooLate) {
		t.Errorf("SkipNext = %v, want too late", err)
	}
	if st := x.s.State(); !st.SkipNext.IsZero() || !x.storedSkip().IsZero() {
		t.Errorf("state = %+v, stored %v; want no skip", st, x.storedSkip())
	}
	if x.s.State().Phase != PhaseCountdown {
		t.Fatal("the restart that came during the skip did not run")
	}
	x.g.waitEntered(t)
	x.g.finish(nil)
	x.waitPhase(PhaseRestarted)
}

// The set time comes while an undo is being stored, and the skip does its
// work: the undo is too late and says so, and the restart does not run.
func TestUndoSkipRacingTheSetTime(t *testing.T) {
	x := newRig(t, at(3, 0), nightly(1))
	if _, _, err := x.s.SkipNext(x.ctx); err != nil {
		t.Fatal(err)
	}
	x.clock.set(at(3, 59))
	g := x.gated(true)
	done := make(chan error, 1)
	go func() { _, _, err := x.s.UndoSkip(x.ctx); done <- err }()
	<-g.written
	x.stepAt(at(4, 0))
	close(g.release)
	if err := <-done; !errors.Is(err, ErrTooLate) {
		t.Errorf("UndoSkip = %v, want too late", err)
	}
	if n, _ := x.g.count(); n != 0 || x.s.State().Phase != PhaseNone {
		t.Error("the skipped restart ran")
	}
	if st := x.s.State(); !st.SkipNext.IsZero() || !st.Next.Equal(at(4, 0).AddDate(0, 0, 1)) || !x.storedSkip().IsZero() {
		t.Errorf("state = %+v, want no skip and tomorrow next", st)
	}
}
