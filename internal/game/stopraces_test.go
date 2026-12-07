package game

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 7.6, 12.9: a start, or an operation's start step, lets go of the
// world's lock a moment before it is no longer asked. A stop that comes in
// that moment acts on the game the start started, and a stop another
// operation keeps out is refused as busy, leaving no stop in the audit log.

// holdRelease holds the next start, or start step, once it has let go of
// the world's lock and before it is no longer asked, until unpark is
// called. unpark may be called more than once, and is called at cleanup.
func holdRelease(t *testing.T, r *rig) (parked <-chan struct{}, unpark func()) {
	p, proceed := make(chan struct{}), make(chan struct{})
	var held, freed sync.Once
	r.c.beforeStartReleased = func() {
		held.Do(func() {
			close(p)
			<-proceed
		})
	}
	unpark = func() { freed.Do(func() { close(proceed) }) }
	t.Cleanup(unpark)
	return p, unpark
}

// waitParked waits until the start is held by holdRelease.
func waitParked(t *testing.T, parked <-chan struct{}) {
	t.Helper()
	select {
	case <-parked:
	case <-time.After(10 * time.Second):
		t.Fatal("the start never let go of the world's lock")
	}
}

// stopWithin asks a graceful stop of id with a deadline, so a stop that
// waits on something that never comes fails the test, with
// context.DeadlineExceeded, rather than hang it.
func stopWithin(r *rig, id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.c.Stop(ctx, id, admin, StopOptions{})
}

// stopsOf lists the stop entries in the audit log.
func (r *rig) stopsOf() []store.AuditEntry {
	var out []store.AuditEntry
	for _, e := range r.audit.list() {
		if e.Action == AuditStop {
			out = append(out, e)
		}
	}
	return out
}

// A switch has presented the new world and started its game, and let go
// of both worlds, but its start step is still asked. A stop naming the
// old world ends that step, which started the new world's game, so it
// stops that game: it never audits the new world and then acts on the
// old one (SPEC 7.6, 7.9).
func TestStopNamingTheOldWorldAsASwitchLetsGoStopsTheNewWorld(t *testing.T) {
	r := newRig(t, rigOptions{})
	a, b := r.twoWorlds()
	r.start(a)
	parked, unpark := holdRelease(t, r)
	switched := make(chan error, 1)
	go func() {
		switched <- r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
	}()
	waitParked(t, parked)
	stopped := make(chan error, 1)
	go func() { stopped <- stopWithin(r, a) }()
	eventually(t, func() bool { return len(r.stopsOf()) > 0 }, "the stop to be audited")
	unpark()
	if err := <-stopped; err != nil {
		t.Fatalf("Stop of the old world = %v, want nil", err)
	}
	if err := <-switched; err != nil {
		t.Errorf("switch = %v, want nil: it was done before the stop", err)
	}
	if s := r.containerStatus(b); s != "exited" {
		t.Errorf("new world's container %s after the stop, want exited", s)
	}
	if stops := r.stopsOf(); len(stops) != 1 || stops[0].WorldID != b {
		t.Errorf("stop audit entries %+v, want one, of the new world %s", stops, b)
	}
	if st := r.waitState(b, StateStopped); st.Operation == nil || st.Operation.Action != AuditStop || st.Operation.Error != "" {
		t.Errorf("new world's last operation %+v, want the stop, done", st.Operation)
	}
}

// stopBusyBesideAFinishedStart asks a stop of id while a start of it,
// done and held by holdRelease, is still asked, and another operation
// holds the world's lock. It returns what the stop returned, unparking the
// start once the stop has returned or been audited.
func stopBusyBesideAFinishedStart(t *testing.T, r *rig, id string, unpark func()) error {
	t.Helper()
	unlock, err := r.worlds.Lock(id)
	if err != nil {
		t.Fatalf("another operation could not take the world: %v", err)
	}
	defer unlock()
	stopped := make(chan error, 1)
	go func() { stopped <- stopWithin(r, id) }()
	var stopErr error
	returned := false
	eventually(t, func() bool {
		select {
		case stopErr = <-stopped:
			returned = true
		default:
		}
		return returned || len(r.stopsOf()) > 0
	}, "the stop to return or be audited")
	unpark()
	if !returned {
		stopErr = <-stopped
	}
	return stopErr
}

// A start is done and has let go of the world's lock, and another
// operation has taken it before the start is no longer asked. A stop asked
// then is kept out by that operation, not by a start: it is refused as
// busy and audits nothing (SPEC 7.6, 12.9).
func TestStopBesideAFinishedStartAndAnotherOperationIsBusyAndAuditsNothing(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Finished start")
	parked, unpark := holdRelease(t, r)
	started := startInBackground(r, id)
	waitParked(t, parked)
	if err := stopBusyBesideAFinishedStart(t, r, id, unpark); !errors.Is(err, world.ErrBusy) {
		t.Errorf("Stop = %v, want busy: another operation holds the world", err)
	}
	if n := len(r.stopsOf()); n != 0 {
		t.Errorf("%d stop audit entries for a stop that did nothing", n)
	}
	if err := <-started; err != nil {
		t.Errorf("start = %v, want nil", err)
	}
	r.waitState(id, StateRunning)
}

// The same holds once an operation's start step is done and has let go of
// the world's lock (SPEC 7.6, 12.9).
func TestStopBesideAFinishedStartStepAndAnotherOperationIsBusyAndAuditsNothing(t *testing.T) {
	for _, tc := range startStepOps {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			stopID, act := tc.prepare(r)
			parked, unpark := holdRelease(t, r)
			result := make(chan error, 1)
			go func() { result <- act() }()
			waitParked(t, parked)
			if err := stopBusyBesideAFinishedStart(t, r, stopID, unpark); !errors.Is(err, world.ErrBusy) {
				t.Errorf("Stop = %v, want busy: another operation holds the world", err)
			}
			if n := len(r.stopsOf()); n != 0 {
				t.Errorf("%d stop audit entries for a stop that did nothing", n)
			}
			if err := <-result; err != nil {
				t.Errorf("%s = %v, want nil", tc.name, err)
			}
			r.waitState(stopID, StateRunning)
		})
	}
}

// A start asked during a restart's stop is overtaken by the restart's
// start step, and has returned busy before a stop is asked. Its return
// leaves the step asked, so the stop still wins over the step (SPEC 7.6).
func TestStopWinsOverARestartsStepPastAStartReturnedDuringIt(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Stop past a returned start")
	r.start(id)
	asked, release := holdStart(r)
	started := startInBackground(r, id)
	<-asked
	stepAsked := holdStartStep(r)
	restarted := make(chan error, 1)
	go func() { restarted <- r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{}) }()
	waitAsked(t, stepAsked, restarted)
	close(release)
	if err := <-started; !errors.Is(err, world.ErrBusy) {
		t.Fatalf("start = %v, want busy: the restart's start overtook it", err)
	}
	if err := stopWithin(r, id); err != nil {
		t.Fatalf("Stop = %v, want nil: the restart's start step is still asked", err)
	}
	if err := <-restarted; !StopEndedStart(err) {
		t.Errorf("restart = %v, want it ended by the stop", err)
	}
	if n := len(r.stopsOf()); n != 1 {
		t.Errorf("%d stop audit entries, want 1", n)
	}
	r.waitState(id, StateStopped)
}
