package game

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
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
	if err := stopOnceParked(t, r, a, unpark); err != nil {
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

// stopOnceParked asks a stop of id while a start, held by holdRelease, is
// still asked. It returns what the stop returned, unparking the start once
// the stop has returned, been audited or begun to wait for the start.
func stopOnceParked(t *testing.T, r *rig, id string, unpark func()) error {
	t.Helper()
	waiting := make(chan struct{})
	var once sync.Once
	r.c.stopWaitsOnStart = func() { once.Do(func() { close(waiting) }) }
	stopped := make(chan error, 1)
	go func() { stopped <- stopWithin(r, id) }()
	var stopErr error
	returned := false
	eventually(t, func() bool {
		select {
		case stopErr = <-stopped:
			returned = true
		case <-waiting:
			return true
		default:
		}
		return returned || len(r.stopsOf()) > 0
	}, "the stop to return, be audited or wait for the start")
	unpark()
	if !returned {
		stopErr = <-stopped
	}
	return stopErr
}

// stopBusyBesideAFinishedStart asks a stop of id while a start of it,
// done and held by holdRelease, is still asked, and another operation
// holds the world's lock. It returns what the stop returned.
func stopBusyBesideAFinishedStart(t *testing.T, r *rig, id string, unpark func()) error {
	t.Helper()
	unlock, err := r.worlds.Lock(id)
	if err != nil {
		t.Fatalf("another operation could not take the world: %v", err)
	}
	defer unlock()
	return stopOnceParked(t, r, id, unpark)
}

// A switch is done and has let go of both worlds, but its start step is
// still asked, and another operation takes the new world. A stop naming
// the old world waits for the step to return, then is kept out of the new
// world by that operation: it is refused as busy, and audits no stop of a
// world it did nothing to (SPEC 7.6, 7.9, 12.9).
func TestStopNamingTheOldWorldAfterASwitchIsDoneIsBusyBesideAnotherOperation(t *testing.T) {
	r := newRig(t, rigOptions{})
	a, b := r.twoWorlds()
	r.start(a)
	parked, unpark := holdRelease(t, r)
	switched := make(chan error, 1)
	go func() {
		switched <- r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
	}()
	waitParked(t, parked)
	unlock, err := r.worlds.Lock(b)
	if err != nil {
		t.Fatalf("another operation could not take the new world: %v", err)
	}
	defer unlock()
	if err := stopOnceParked(t, r, a, unpark); !errors.Is(err, world.ErrBusy) {
		t.Errorf("Stop of the old world = %v, want busy: another operation holds the new world", err)
	}
	if stops := r.stopsOf(); len(stops) != 0 {
		t.Errorf("stop audit entries %+v for a stop that did nothing", stops)
	}
	if err := <-switched; err != nil {
		t.Errorf("switch = %v, want nil: it was done before the stop", err)
	}
	if s := r.containerStatus(b); s != "running" {
		t.Errorf("new world's container %s, want running", s)
	}
}

// A start is over, done or refused, but still asked, and its world's game
// is in game with RCON not answering. A stop asked then did not end that
// start, so it is refused as any stop of such a game is, and the admin is
// offered a forced stop: it never stops the game without a save (SPEC 7.6).
func TestStopBesideAStartThatIsOverRefusesWithoutRCON(t *testing.T) {
	for _, tc := range []struct {
		name string
		// ask asks a start of id that is over and held by holdRelease. It
		// returns where its result arrives, whether that is the result
		// wanted, and holdRelease's unpark.
		ask func(t *testing.T, r *rig, id string) (<-chan error, func(error) bool, func())
	}{
		{"done", func(t *testing.T, r *rig, id string) (<-chan error, func(error) bool, func()) {
			parked, unpark := holdRelease(t, r)
			started := startInBackground(r, id)
			waitParked(t, parked)
			return started, func(err error) bool { return err == nil }, unpark
		}},
		{"refused busy", func(t *testing.T, r *rig, id string) (<-chan error, func(error) bool, func()) {
			r.start(id)
			parked, unpark := holdRelease(t, r)
			unlock, err := r.worlds.Lock(id)
			if err != nil {
				t.Fatalf("another operation could not take the world: %v", err)
			}
			started := startInBackground(r, id)
			waitParked(t, parked)
			unlock()
			return started, func(err error) bool { return errors.Is(err, world.ErrBusy) }, unpark
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Over and deaf")
			started, want, unpark := tc.ask(t, r, id)
			r.game.SetRCONRefuse(ContainerName(id), true)
			if err := stopOnceParked(t, r, id, unpark); !errors.Is(err, ErrRCONUnreachable) {
				t.Errorf("Stop = %v, want ErrRCONUnreachable: the stop ended no start", err)
			}
			if s := r.containerStatus(id); s != "running" {
				t.Errorf("container %s after the stop, want running: it was stopped without a save", s)
			}
			if err := <-started; !want(err) {
				t.Errorf("start = %v", err)
			}
		})
	}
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

// A Start asked but not yet holding the world's lock, which a stop has
// taken and decided to end it, tries the lock before the stop ends it. The
// lock is refused it, but by the stop that ends it, so it reports the stop
// as any start a stop ended does, never busy, and is counted the same
// (SPEC 7.6, 24.6).
func TestStartRefusedTheLockByTheStopEndingItReportsTheStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Refused by the stop")
	asked, tryLock := make(chan struct{}), make(chan struct{})
	r.c.afterStartAsked = func(context.Context) {
		close(asked)
		<-tryLock
	}
	refused := startsOf(id, telemetry.ResultRefused)
	result := startInBackground(r, id)
	<-asked
	var startErr error
	r.c.stopEndsStart = func() {
		close(tryLock)
		startErr = <-result
	}
	if err := stopWithin(r, id); err != nil {
		t.Fatalf("Stop = %v, want nil: it ended the start", err)
	}
	if !StopEndedStart(startErr) {
		t.Errorf("start = %v, want it to say the stop ended it", startErr)
	}
	if d := startsOf(id, telemetry.ResultRefused) - refused; d != 1 {
		t.Errorf("refused starts rose by %v, want 1", d)
	}
	if n := len(r.calls("POST /containers/create")); n != 0 {
		t.Errorf("%d containers created for a start the stop ended", n)
	}
	if stops := r.stopsOf(); len(stops) != 1 || stops[0].WorldID != id {
		t.Errorf("stop audit entries %+v, want one, of %s", stops, id)
	}
}

// holdLaunched holds the next start, or start step, once its game is in
// game and answers over RCON and before it returns or lets go of the
// world's lock, until unpark is called. unpark may be called more than
// once, and is called at cleanup.
func holdLaunched(t *testing.T, r *rig) (parked <-chan struct{}, unpark func()) {
	p, proceed := make(chan struct{}), make(chan struct{})
	var held, freed sync.Once
	r.c.afterStartLaunched = func() {
		held.Do(func() {
			close(p)
			<-proceed
		})
	}
	unpark = func() { freed.Do(func() { close(proceed) }) }
	t.Cleanup(unpark)
	return p, unpark
}

// A start, or an operation's start step, has seen its game in game and
// answer over RCON, but has not yet returned or let go of the world's
// lock, and RCON then stops answering. A stop asked then finds a running
// game, not a starting one: it waits for the start, ends nothing, and is
// refused with ErrRCONUnreachable, so the admin is offered a forced stop.
// It never stops the game without a save (SPEC 7.6, 8.7).
func TestStopAfterAStartsGameAnswersTreatsItAsRunning(t *testing.T) {
	type launchCase struct {
		name string
		// prepare returns the world to stop, the world whose game the
		// start starts, and the start to run.
		prepare func(r *rig) (stopID, gameID string, act func() error)
	}
	cases := []launchCase{
		{"start", func(r *rig) (string, string, func() error) {
			id := r.newWorld("Launched then deaf")
			return id, id, func() error { return r.c.Start(context.Background(), id, admin, StartOptions{}) }
		}},
		{"switch naming the old world", func(r *rig) (string, string, func() error) {
			a, b := r.twoWorlds()
			r.start(a)
			return a, b, func() error {
				return r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
			}
		}},
	}
	for _, op := range startStepOps {
		cases = append(cases, launchCase{op.name, func(r *rig) (string, string, func() error) {
			id, act := op.prepare(r)
			return id, id, act
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			stopID, gameID, act := tc.prepare(r)
			parked, unpark := holdLaunched(t, r)
			result := make(chan error, 1)
			go func() { result <- act() }()
			select {
			case <-parked:
			case err := <-result:
				t.Fatalf("%s returned %v before its game answered", tc.name, err)
			case <-time.After(10 * time.Second):
				t.Fatal("the start's game never answered over RCON")
			}
			r.game.SetRCONRefuse(ContainerName(gameID), true)
			if err := stopOnceParked(t, r, stopID, unpark); !errors.Is(err, ErrRCONUnreachable) {
				t.Errorf("Stop = %v, want ErrRCONUnreachable: the game was running", err)
			}
			if s := r.containerStatus(gameID); s != "running" {
				t.Errorf("container %s after the stop, want running: it was stopped without a save", s)
			}
			if err := <-result; err != nil {
				t.Errorf("%s = %v, want nil: its game was running before the stop", tc.name, err)
			}
		})
	}
}
