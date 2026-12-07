package game

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 7.6: a stop asked while a start is in progress wins, whatever start
// was asked. A restart, an update, a mod change, a restore and a switch
// each end in a start; a graceful stop asked during that start step ends
// the operation, as it ends a plain start, instead of being refused as
// busy. The stop is what the admin asked for last, so the game ends
// stopped and the operation reports that the stop ended it.

// startStepOp is an operation that stops a running game and starts it
// again, with the world whose start step a stop is asked of.
type startStepOp struct {
	name string
	op   telemetry.Op
	// prepare leaves a game running and returns the world to stop and the
	// operation to run.
	prepare func(r *rig) (stopID string, act func() error)
}

var startStepOps = []startStepOp{
	{"restart", telemetry.OpRestart, func(r *rig) (string, func() error) {
		id := r.newWorld("Restart then stop")
		r.start(id)
		return id, func() error {
			return r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
		}
	}},
	{"update", telemetry.OpUpdate, func(r *rig) (string, func() error) {
		id := r.versionWorld("Update then stop", "2.0.77", "2.0.77-no-space-age.zip")
		r.game.SetImage(ImageRef("2.1.24"), true)
		r.start(id)
		return id, func() error {
			return r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
		}
	}},
	{"mod change", telemetry.OpMods, func(r *rig) (string, func() error) {
		id := r.newWorld("Mods then stop")
		r.start(id)
		op := r.modOp(id, "nothing")
		return id, func() error { return r.applyMods(id, op) }
	}},
	{"restore", telemetry.OpRestore, func(r *rig) (string, func() error) {
		id := r.newWorld("Restore then stop")
		snap, err := r.worlds.TakeSnapshot(id, "kept", admin.Username)
		if err != nil {
			r.t.Fatal(err)
		}
		r.start(id)
		return id, func() error {
			_, err := r.c.Restore(context.Background(), id, admin, snap.Name, StopOptions{})
			return err
		}
	}},
	{"switch", telemetry.OpSwitch, func(r *rig) (string, func() error) {
		a, b := r.twoWorlds()
		r.start(a)
		return b, func() error {
			return r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
		}
	}},
}

// holdStartStep makes the next start step wait, once it is asked, until
// something ends it. It returns where the step's asking is announced.
func holdStartStep(r *rig) <-chan struct{} {
	asked := make(chan struct{})
	var once sync.Once
	r.c.afterStartStepAsked = func(ctx context.Context) {
		once.Do(func() { close(asked) })
		<-ctx.Done()
	}
	return asked
}

// waitAsked waits until the start step is asked, failing when the
// operation returns first or the step never comes.
func waitAsked(t *testing.T, asked <-chan struct{}, result <-chan error) {
	t.Helper()
	select {
	case <-asked:
	case err := <-result:
		t.Fatalf("the operation returned %v before its start step", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the start step was never asked")
	}
}

func TestStopDuringAnOperationsStartStepWins(t *testing.T) {
	for _, tc := range startStepOps {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			stopID, act := tc.prepare(r)
			creates := len(r.calls("POST /containers/create"))
			asked := holdStartStep(r)
			result := make(chan error, 1)
			go func() { result <- act() }()
			waitAsked(t, asked, result)
			if err := r.c.Stop(context.Background(), stopID, admin, StopOptions{}); err != nil {
				t.Fatalf("Stop = %v, want nil: a stop during the %s's start step wins", err, tc.name)
			}
			if err := <-result; !StopEndedStart(err) {
				t.Errorf("%s = %v, want it to say the stop ended it", tc.name, err)
			}
			if n := len(r.calls("POST /containers/create")) - creates; n != 0 {
				t.Errorf("%d containers created by a start the stop ended", n)
			}
			st := r.waitState(stopID, StateStopped)
			if st.Operation == nil || st.Operation.Action != AuditStop || st.Operation.Error != "" {
				t.Errorf("last operation %+v, want the stop, done", st.Operation)
			}
			if a := r.actions(); len(a) == 0 || a[len(a)-1] != AuditStop {
				t.Errorf("audit %v, want the stop last", a)
			}
		})
	}
}

// rconBlankRig is a rig whose game containers get no address once blank
// is set, so a game started after that loads but never answers RCON.
func rconBlankRig(t *testing.T) (*rig, *atomic.Bool) {
	r := newRig(t, rigOptions{noRun: true})
	blank := new(atomic.Bool)
	r.proxyDocker(rigOptions{}, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if !blank.Load() || req.Method != http.MethodGet || !strings.Contains(req.URL.Path, "/containers/") ||
			!strings.HasSuffix(req.URL.Path, "/json") || strings.HasSuffix(req.URL.Path, "/containers/json") {
			next.ServeHTTP(w, req)
			return
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, req)
		body := ipAddress.ReplaceAll(rec.Body.Bytes(), []byte(`"IPAddress":""`))
		for k, v := range rec.Header() {
			if k != "Content-Length" {
				w.Header()[k] = v
			}
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	})
	return r, blank
}

// stopWhileWaitingOnRCON runs act until the game it starts waits on RCON,
// then asks a graceful stop of stopID. The stop ends the operation and
// stops the game the operation started, gameID's, without a warning or a
// save, since no player can have joined before RCON answered (SPEC 7.6,
// 8.7). It returns what act returned.
func stopWhileWaitingOnRCON(t *testing.T, r *rig, blank *atomic.Bool, stopID, gameID string, act func() error) error {
	t.Helper()
	result := make(chan error, 1)
	go func() { result <- act() }()
	eventually(t, func() bool {
		op := r.c.Status(gameID).Operation
		if op == nil || op.Action == AuditStop {
			return false
		}
		if stepState(op, StepStopContainer) == StepDone {
			// The operation's own stop has saved; the new run gets no address.
			blank.Store(true)
		}
		return !op.Done && stepState(op, StepRCON) == StepProgress
	}, "the operation to wait on RCON")
	saves := countOf(r.commands(gameID), "/server-save")
	if err := r.c.Stop(context.Background(), stopID, admin, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v, want nil: it ended the operation's start", err)
	}
	err := <-result
	if s := r.containerStatus(gameID); s != "exited" {
		t.Errorf("container %s after the stop, want exited", s)
	}
	if n := countOf(r.commands(gameID), "/server-save") - saves; n != 0 {
		t.Errorf("%d saves by the stop, want none: the new run was not in game", n)
	}
	if st := r.waitState(gameID, StateStopped); !st.LastCrash.IsZero() {
		t.Error("the stop was counted as a crash")
	}
	return err
}

// The operation's game is up and waits on RCON when the stop is asked:
// the stop ends the operation, whichever it is (SPEC 7.6).
func TestStopWhileAnOperationsGameWaitsOnRCONWins(t *testing.T) {
	for _, tc := range startStepOps {
		t.Run(tc.name, func(t *testing.T) {
			r, blank := rconBlankRig(t)
			stopID, act := tc.prepare(r)
			if err := stopWhileWaitingOnRCON(t, r, blank, stopID, stopID, act); !StopEndedStart(err) {
				t.Errorf("%s = %v, want it to say the stop ended it", tc.name, err)
			}
		})
	}
}

// A switch holds both its worlds, and until the new world is presented the
// old one is still the active world, so a stop may name either. A stop
// naming either wins over the switch's start step (SPEC 7.6). One asked
// before the new world is presented leaves the old world active.
func TestStopNamingEitherWorldDuringASwitchsStartStepWins(t *testing.T) {
	for _, old := range []bool{true, false} {
		name := map[bool]string{true: "old world", false: "new world"}[old]
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			a, b := r.twoWorlds()
			r.start(a)
			stopID := b
			if old {
				stopID = a
			}
			creates := len(r.calls("POST /containers/create"))
			asked := holdStartStep(r)
			result := make(chan error, 1)
			go func() {
				result <- r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
			}()
			waitAsked(t, asked, result)
			if err := r.c.Stop(context.Background(), stopID, admin, StopOptions{}); err != nil {
				t.Fatalf("Stop of the %s = %v, want nil: it wins over the switch's start", name, err)
			}
			if err := <-result; !StopEndedStart(err) {
				t.Errorf("switch = %v, want it to say the stop ended it", err)
			}
			if n := len(r.calls("POST /containers/create")) - creates; n != 0 {
				t.Errorf("%d containers created by a start the stop ended", n)
			}
			if got := r.active(); got != a {
				t.Errorf("active world %q, want the old world %q: the new one was never presented", got, a)
			}
			r.waitState(a, StateStopped)
			r.waitState(b, StateStopped)
			if acts := r.actions(); countOf(acts, AuditStop) != 1 || acts[len(acts)-1] != AuditStop {
				t.Errorf("audit %v, want one stop, last", acts)
			}
		})
	}
}

// A stop naming the old world once the new one is presented and its game
// waits on RCON stops the new world's game: that is the start it ends
// (SPEC 7.6, 7.9).
func TestStopNamingTheOldWorldWhileASwitchsGameWaitsOnRCONWins(t *testing.T) {
	r, blank := rconBlankRig(t)
	a, b := r.twoWorlds()
	r.start(a)
	err := stopWhileWaitingOnRCON(t, r, blank, a, b, func() error {
		return r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, true)
	})
	if !StopEndedStart(err) {
		t.Errorf("switch = %v, want it to say the stop ended it", err)
	}
	if got := r.active(); got != b {
		t.Errorf("active world %q, want the presented world %q", got, b)
	}
	r.waitState(a, StateStopped)
}

// A start asked while another operation holds the world's lock has not
// begun: it will be refused as busy. A stop asked then finds that
// operation, not a start, so it is refused as busy too, and leaves no stop
// in the audit log: it did nothing (SPEC 7.6, 12.9). The start goes on.
func TestStopRefusedAsBusyBesideAWaitingStartAuditsNothing(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Held")
	unlock, err := r.worlds.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	asked, release := make(chan struct{}), make(chan struct{})
	r.c.afterStartAsked = func(context.Context) {
		close(asked)
		<-release
	}
	result := startInBackground(r, id)
	<-asked
	var once sync.Once
	free := func() {
		once.Do(func() {
			unlock()
			close(release)
		})
	}
	t.Cleanup(free)
	if err := stopWithin(r, id); !errors.Is(err, world.ErrBusy) {
		t.Fatalf("Stop = %v, want busy at once: another operation holds the world", err)
	}
	if n := countOf(r.actions(), AuditStop); n != 0 {
		t.Errorf("%d stop audit entries for a stop that did nothing", n)
	}
	free()
	if err := <-result; err != nil {
		t.Errorf("start = %v, want it to run: the stop was refused", err)
	}
	r.waitState(id, StateRunning)
}

// holdStart holds the next Start once it is asked, before it takes the
// world's lock, until release is closed.
func holdStart(r *rig) (asked, release chan struct{}) {
	asked, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.c.afterStartAsked = func(context.Context) {
		once.Do(func() { close(asked) })
		<-release
	}
	return asked, release
}

// A start asked during a restart's stop is still asked when the restart
// reaches its start step. The restart's start goes ahead, and the start
// asked meanwhile is refused as busy (SPEC 7.6).
func TestRestartStartsPastAStartAskedDuringIt(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Restart past a start")
	r.start(id)
	asked, release := holdStart(r)
	started := startInBackground(r, id)
	<-asked
	restarted := make(chan error, 1)
	go func() { restarted <- r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{}) }()
	eventually(t, func() bool {
		op := r.c.Status(id).Operation
		return op != nil && op.Action == AuditRestart && stepState(op, StepStopContainer) == StepDone
	}, "the restart's stop to be done")
	close(release)
	if err := <-restarted; err != nil {
		t.Errorf("restart = %v, want it to start the game", err)
	}
	if err := <-started; !errors.Is(err, world.ErrBusy) {
		t.Errorf("start = %v, want busy", err)
	}
	r.waitState(id, StateRunning)
}

// A start asked during a restart's stop does not keep a stop asked during
// the restart's start step from winning, and the stop is audited once
// (SPEC 7.6, 12.9).
func TestStopWinsOverARestartsStepPastAStartAskedDuringIt(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Stop past a start")
	r.start(id)
	asked, release := holdStart(r)
	defer close(release)
	started := startInBackground(r, id)
	<-asked
	stepAsked := holdStartStep(r)
	restarted := make(chan error, 1)
	go func() { restarted <- r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{}) }()
	waitAsked(t, stepAsked, restarted)
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v, want nil", err)
	}
	if err := <-restarted; !StopEndedStart(err) {
		t.Errorf("restart = %v, want it ended by the stop", err)
	}
	if n := countOf(r.actions(), AuditStop); n != 1 {
		t.Errorf("%d stop audit entries, want 1", n)
	}
	r.waitState(id, StateStopped)
	release <- struct{}{}
	if err := <-started; !errors.Is(err, world.ErrBusy) {
		t.Errorf("start = %v, want busy: the restart's start overtook it", err)
	}
}

// SPEC 24.6, 7.13: a start a graceful stop overtook before it began did
// nothing, so it counts as refused, as one a forced stop overtook does,
// and so does the start of its world.
func TestStartOvertakenByAStopCountsAsRefused(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Overtaken")
	asked := make(chan struct{})
	r.c.afterStartAsked = func(ctx context.Context) {
		close(asked)
		<-ctx.Done()
	}
	refused, failed := opsOf(telemetry.OpStart, telemetry.ResultRefused), opsOf(telemetry.OpStart, telemetry.ResultFailed)
	sRefused, sFailed := startsOf(id, telemetry.ResultRefused), startsOf(id, telemetry.ResultFailed)
	result := startInBackground(r, id)
	<-asked
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !StopEndedStart(err) {
		t.Fatalf("start = %v, want it ended by the stop", err)
	}
	if d := opsOf(telemetry.OpStart, telemetry.ResultRefused) - refused; d != 1 {
		t.Errorf("refused starts rose by %v, want 1", d)
	}
	if d := opsOf(telemetry.OpStart, telemetry.ResultFailed) - failed; d != 0 {
		t.Errorf("failed starts rose by %v, want 0", d)
	}
	if d := startsOf(id, telemetry.ResultRefused) - sRefused; d != 1 {
		t.Errorf("refused game starts rose by %v, want 1", d)
	}
	if d := startsOf(id, telemetry.ResultFailed) - sFailed; d != 0 {
		t.Errorf("failed game starts rose by %v, want 0", d)
	}
}

// An operation whose start step a stop ended had already stopped the game
// and changed what it came to change, so it counts as failed, as one a
// forced stop interrupts does (SPEC 7.13, 24.6).
func TestOperationEndedInItsStartStepCountsAsFailed(t *testing.T) {
	for _, tc := range startStepOps {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			stopID, act := tc.prepare(r)
			asked := holdStartStep(r)
			refused, failed := opsOf(tc.op, telemetry.ResultRefused), opsOf(tc.op, telemetry.ResultFailed)
			result := make(chan error, 1)
			go func() { result <- act() }()
			waitAsked(t, asked, result)
			if err := r.c.Stop(context.Background(), stopID, admin, StopOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := <-result; !StopEndedStart(err) {
				t.Fatalf("%s = %v, want it ended by the stop", tc.name, err)
			}
			if d := opsOf(tc.op, telemetry.ResultFailed) - failed; d != 1 {
				t.Errorf("failed %s rose by %v, want 1", tc.op, d)
			}
			if d := opsOf(tc.op, telemetry.ResultRefused) - refused; d != 0 {
				t.Errorf("refused %s rose by %v, want 0", tc.op, d)
			}
		})
	}
}

// A start asked while another operation's start step is registered is
// refused as busy, and the operation's step is not lost (SPEC 7.6).
func TestStartDuringAnOperationsStartStepIsBusy(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Busy")
	r.start(id)
	asked := holdStartStep(r)
	result := make(chan error, 1)
	go func() { result <- r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{}) }()
	waitAsked(t, asked, result)
	if err := r.c.Start(context.Background(), id, admin, StartOptions{}); !errors.Is(err, world.ErrBusy) {
		t.Errorf("a start during the restart's start step = %v, want busy", err)
	}
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v, want nil", err)
	}
	if err := <-result; !StopEndedStart(err) {
		t.Errorf("restart = %v, want it ended by the stop", err)
	}
}

// StopEndedStart knows a start a graceful stop ended, wrapped or not, and
// no other start failure (SPEC 7.6, 7.12).
func TestStopEndedStart(t *testing.T) {
	asked := &StartError{Kind: StartStopAsked}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{asked, true},
		{fmt.Errorf("restart: %w", asked), true},
		{&StartError{Kind: StartLoadFailed}, false},
		{ErrStartFailed, false},
		{ErrCancelled, false},
		{nil, false},
	} {
		if got := StopEndedStart(c.err); got != c.want {
			t.Errorf("StopEndedStart(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
