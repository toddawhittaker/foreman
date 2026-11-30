package game

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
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

// The start's game is in game but RCON does not answer yet: a stop ends the
// start and stops the game without a warning or save, since no player can
// have joined before RCON answered (SPEC 7.6, 8.7). Before, the stop
// planned a save over RCON that could not run, and the game kept running.
func TestStopAskedWhileTheStartWaitsOnRCONWins(t *testing.T) {
	for _, tc := range []struct{ name, ip string }{
		// Docker gives no address yet, so there is no RCON client.
		{"no address", ""},
		// An address where nothing answers (TEST-NET-1, RFC 5737).
		{"no answer", "192.0.2.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			r.proxyDocker(rigOptions{}, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
				if req.Method != http.MethodGet || !strings.Contains(req.URL.Path, "/containers/") || !strings.HasSuffix(req.URL.Path, "/json") ||
					strings.HasSuffix(req.URL.Path, "/containers/json") {
					next.ServeHTTP(w, req)
					return
				}
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, req)
				body := ipAddress.ReplaceAll(rec.Body.Bytes(), []byte(`"IPAddress":"`+tc.ip+`"`))
				for k, v := range rec.Header() {
					if k != "Content-Length" {
						w.Header()[k] = v
					}
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(body)
			})
			id := r.newWorld("RCON late")
			result := startInBackground(r, id)
			eventually(t, func() bool {
				op := r.c.Status(id).Operation
				return op != nil && !op.Done && stepState(op, StepRCON) == StepProgress
			}, "the start to wait on RCON")
			if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
				t.Fatalf("Stop = %v, want nil: it ended the start", err)
			}
			err := <-result
			if se, ok := errors.AsType[*StartError](err); !ok || se.Kind != StartStopAsked {
				t.Errorf("start = %v, want it to say the stop ended it", err)
			}
			if s := r.containerStatus(id); s != "exited" {
				t.Errorf("container %s after the stop, want exited", s)
			}
			if st := r.waitState(id, StateStopped); st.Operation == nil || st.Operation.Error != "" {
				t.Errorf("the stop's result %+v, want it to have succeeded", st.Operation)
			}
		})
	}
}

var ipAddress = regexp.MustCompile(`"IPAddress":"[^"]*"`)

// A Stop that ends a second Start asked of a game already in game, whose
// RCON answers, still warns and saves: players may be on, and the start it
// ended made no container of its own (SPEC 8.7).
func TestStopEndingAStartOfARunningGameStillSaves(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Already running")
	r.start(id)
	if st := r.waitState(id, StateRunning); st.State != StateRunning {
		t.Fatalf("state %s, want running", st.State)
	}
	asked := make(chan struct{})
	r.c.afterStartAsked = func(ctx context.Context) {
		close(asked)
		<-ctx.Done()
	}
	result := startInBackground(r, id)
	select {
	case <-asked:
	case err := <-result:
		t.Fatalf("the second start returned %v without being asked", err)
	}
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v, want nil", err)
	}
	if err := <-result; err == nil {
		t.Error("the second start = nil, want it refused or ended by the stop")
	}
	st := r.waitState(id, StateStopped)
	if st.Operation == nil || st.Operation.Action != AuditStop {
		t.Fatalf("operation %+v, want the stop", st.Operation)
	}
	if s := stepState(st.Operation, StepSave); s != StepDone {
		t.Errorf("save step %s, want done: a running game was stopped without a save", s)
	}
}
