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

// The restart's game is up and waits on RCON when the stop is asked: the
// stop ends the restart and stops the game it started, without a warning
// or a save, since no player can have joined before RCON answered (SPEC
// 7.6, 8.7).
func TestStopWhileARestartsGameWaitsOnRCONWins(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	var blank atomic.Bool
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
	id := r.newWorld("Restart waits on RCON")
	r.start(id)
	saves := countOf(r.commands(id), "/server-save")
	result := make(chan error, 1)
	go func() {
		result <- r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
	}()
	eventually(t, func() bool {
		op := r.c.Status(id).Operation
		if op != nil && op.Action == AuditRestart && stepState(op, StepStopContainer) == StepDone {
			// The restart's own stop has saved; the new run gets no address.
			blank.Store(true)
		}
		return op != nil && op.Action == AuditRestart && !op.Done && stepState(op, StepRCON) == StepProgress
	}, "the restart to wait on RCON")
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v, want nil: it ended the restart's start", err)
	}
	if err := <-result; !StopEndedStart(err) {
		t.Errorf("restart = %v, want it to say the stop ended it", err)
	}
	if s := r.containerStatus(id); s != "exited" {
		t.Errorf("container %s after the stop, want exited", s)
	}
	if n := countOf(r.commands(id), "/server-save") - saves; n != 1 {
		t.Errorf("%d saves, want only the restart's own: the new run was not in game", n)
	}
	if st := r.waitState(id, StateStopped); !st.LastCrash.IsZero() {
		t.Error("the stop was counted as a crash")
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
