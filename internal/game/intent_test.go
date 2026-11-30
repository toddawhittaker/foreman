package game

import (
	"context"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
)

// These pin what each place that says whether the game should run, or
// that Foreman is stopping it, changes in the state shown: an exit nobody
// asked for is a crash, and an exit Foreman asked for is not (SPEC 7.6,
// 8.7, 8.9). The monitor does not run on its own here; each test takes its
// looks by hand.

// exitAndLook makes world id's game exit by itself, with no restart by
// Docker, and returns its status once c has taken in the exit.
func exitAndLook(t *testing.T, r *rig, c *Controller, id string) Status {
	t.Helper()
	drainPoke(c)
	r.game.Daemon().Exit(r.container(id).ID, 1, false)
	awaitPoke(t, c)
	c.tick(context.Background())
	return c.Status(id)
}

// A game Foreman started that exits by itself crashed (SPEC 8.7).
func TestStartedGameThatExitsCrashed(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Started")
	r.start(id)
	if st := exitAndLook(t, r, r.c, id); st.State != StateCrashed {
		t.Errorf("state %s after the game exited by itself, want %s", st.State, StateCrashed)
	}
}

// While Foreman is stopping a running game it shows as stopping, and its
// exit is no crash. When Docker refuses the stop, the game is again one
// whose exit is a crash (SPEC 7.6).
func TestMarkStoppingAndItsRestore(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Marked")
	r.start(id)
	w := r.c.world(id)
	restore := r.c.markStopping(w)
	if st := r.c.Status(id); st.State != StateStopping {
		t.Errorf("state %s once marked as stopping, want %s", st.State, StateStopping)
	}
	restore()
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("state %s once the mark was put back, want %s", st.State, StateRunning)
	}
	if st := exitAndLook(t, r, r.c, id); st.State != StateCrashed {
		t.Errorf("state %s after an exit once the mark was put back, want %s", st.State, StateCrashed)
	}

	r2 := newRig(t, rigOptions{noRun: true})
	id2 := r2.newWorld("Marked and exited")
	r2.start(id2)
	r2.c.markStopping(r2.c.world(id2))
	if st := exitAndLook(t, r2, r2.c, id2); st.State != StateStopped {
		t.Errorf("state %s after the exit Foreman asked for, want %s", st.State, StateStopped)
	}
}

// A stop that did not happen, followed by a new run of the same container,
// leaves a game whose next exit is a crash again (SPEC 7.6, 8.7).
func TestNewRunAfterAStopThatDidNotHappenCanCrash(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("Ran again")
	r.start(id)
	cid := r.container(id).ID
	r.c.markStopping(r.c.world(id))
	d := r.game.Daemon()
	drainPoke(r.c)
	d.Exit(cid, 1, false)
	awaitPoke(t, r.c)
	d.Restart(cid)
	r.c.tick(context.Background())
	if st := r.c.Status(id); st.State == StateStopping {
		t.Fatalf("state %s once the game ran again", st.State)
	}
	if st := exitAndLook(t, r, r.c, id); st.State != StateCrashed {
		t.Errorf("state %s after the new run exited by itself, want %s", st.State, StateCrashed)
	}
}

// A game taken on while running, or while Docker restarts it, is one whose
// exit is a crash (SPEC 3.8, 8.7).
func TestTakenOnGameThatExitsCrashed(t *testing.T) {
	for _, restarting := range []bool{false, true} {
		name := "running"
		if restarting {
			name = "restarting"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{noRun: true})
			id := r.newWorld("Taken on")
			r.start(id)
			cid := r.container(id).ID
			d := r.game.Daemon()
			if restarting {
				drainPoke(r.c)
				d.Exit(cid, 1, false)
				awaitPoke(t, r.c)
				d.WillRestart(cid)
			}
			c2 := r.newController(rigOptions{})
			c2.tick(context.Background())
			if restarting {
				d.Restart(cid)
				c2.tick(context.Background())
			}
			// Taken on after Docker restarted it, the game shows as crashed
			// until it is back in game, so only its container is checked.
			if cs := r.container(id); cs.Status != "running" {
				t.Fatalf("container %s once taken on, want running", cs.Status)
			}
			if st := exitAndLook(t, r, c2, id); st.State != StateCrashed {
				t.Errorf("state %s after the game taken on exited by itself, want %s", st.State, StateCrashed)
			}
		})
	}
}

// A crash-loop stop asked for again, after Docker refused the first, is
// Foreman's own stop: its exit does not undo the out-of-memory kill that
// names the loop (SPEC 8.7, 8.9).
func TestRetriedCrashLoopStopKeepsOutOfMemory(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	id := r.newWorld("OOM retried")
	r.start(id)
	ctx := context.Background()
	d := r.game.Daemon()
	cid := r.container(id).ID
	w := r.c.world(id)
	stopWaiting := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.crashStopping
	}

	drainPoke(r.c)
	d.Exit(cid, 137, true)
	awaitPoke(t, r.c)
	for range CrashLoopCount - 1 {
		d.Restart(cid)
		d.Exit(cid, 137, true)
	}
	d.Restart(cid)
	d.SetCallFailure("POST", "stop", 500, "daemon busy")
	r.c.tick(ctx)
	// Crashed until the crash-loop stop holds (SPEC 8.9).
	if st := r.c.Status(id); st.State != StateCrashed || st.Crash.Kind != crashreasons.OutOfMemory {
		t.Fatalf("on the look that found the loop: state %s, kind %q", st.State, st.Crash.Kind)
	}
	stops := func() int { return len(r.calls("POST /containers/" + cid + "/stop")) }
	eventually(t, func() bool { return stops() >= 1 && !stopWaiting() }, "the refused stop")
	d.SetCallFailure("POST", "stop", 0, "")
	r.c.tick(ctx)
	eventually(t, func() bool { return r.container(id).Status == "exited" && !stopWaiting() }, "the retried stop")
	r.c.tick(ctx)
	if st := r.c.Status(id); st.State != StateCrashLooping || st.Crash.Kind != crashreasons.OutOfMemory {
		t.Errorf("after Foreman's retried stop: state %s, kind %q; want %s, %q",
			st.State, st.Crash.Kind, StateCrashLooping, crashreasons.OutOfMemory)
	}
}
