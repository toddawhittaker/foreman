package game

import (
	"context"
	"testing"
	"time"
)

// restoreRig is a world with a snapshot to restore, taken while stopped.
func restoreRig(t *testing.T, opts rigOptions, name string) (*rig, string, string) {
	t.Helper()
	r := newRig(t, opts)
	id := r.newWorld(name)
	snap, err := r.c.Snapshot(context.Background(), id, admin, "good")
	if err != nil {
		t.Fatal(err)
	}
	return r, id, snap.Name
}

func (r *rig) restore(id, snap string) {
	r.t.Helper()
	if _, err := r.c.Restore(context.Background(), id, admin, snap, StopOptions{}); err != nil {
		r.t.Fatalf("restore %s: %v", snap, err)
	}
}

// SPEC 19.3, 8.9, 6.5: the crash-loop guard stopped the world, and Undo
// (a restore of the snapshot before the bad change) brings it back in game
// in one click, with no start of its own.
func TestRestoreStartsAGuardStoppedWorld(t *testing.T) {
	r, id, snap := restoreRig(t, rigOptions{}, "Guard stopped")
	r.start(id)
	r.game.SetCrashLoop(ContainerName(id), true)
	r.waitState(id, StateCrashLooping)
	eventually(t, func() bool { return r.container(id).Status == "exited" }, "the guard's stop to hold")
	// The snapshot is the fix: the next run loads.
	r.game.SetCrashLoop(ContainerName(id), false)
	r.restore(id, snap)
	r.waitState(id, StateRunning)
}

// SPEC 19.3, 8.9, 6.5: a restore while the game still crash-loops, before
// the guard's stop has held, also ends with the game running.
func TestRestoreStartsACrashLoopingWorld(t *testing.T) {
	r, id, snap := restoreRig(t, rigOptions{noRun: true}, "Still looping")
	s := newSlowStops(t, r)
	r.start(id)
	r.game.SetCrashLoop(ContainerName(id), true)
	eventually(t, func() bool { return s.peak() == 1 }, "the crash-loop stop")
	r.game.SetCrashLoop(ContainerName(id), false)
	// The restore's own stop waits behind the guard's; both are let
	// through once the restore has begun.
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.free()
	}()
	r.restore(id, snap)
	r.waitState(id, StateRunning)
}

// SPEC 6.5: a world an admin stopped stays stopped after a restore.
func TestRestoreKeepsAStoppedWorldStopped(t *testing.T) {
	r, id, snap := restoreRig(t, rigOptions{}, "Admin stopped")
	r.start(id)
	r.waitState(id, StateRunning)
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatalf("stop: %v", err)
	}
	r.waitState(id, StateStopped)
	starts := len(r.calls("POST /containers/create"))
	r.restore(id, snap)
	time.Sleep(100 * time.Millisecond) // several polls
	if st := r.c.Status(id).State; st != StateStopped {
		t.Errorf("after the restore the world is %s, want stopped", st)
	}
	if n := len(r.calls("POST /containers/create")); n != starts {
		t.Errorf("the restore started the game: %d starts, want %d", n, starts)
	}
}

// SPEC 6.5: a running world is stopped, restored and started again.
func TestRestoreStartsARunningWorldAgain(t *testing.T) {
	r, id, snap := restoreRig(t, rigOptions{}, "Running")
	r.start(id)
	prev := r.waitState(id, StateRunning).StartedAt
	r.restore(id, snap)
	st := r.waitState(id, StateRunning)
	if !st.StartedAt.After(prev) {
		t.Errorf("the game's start time is %v, want a new run after %v", st.StartedAt, prev)
	}
}

// SPEC 5.3, 7.9: a world left crash-looped by a switch away from it is no
// longer the active one, so its restore does not start it beside the
// active world.
func TestRestoreLeavesASwitchedAwayCrashLoopStopped(t *testing.T) {
	r := newRig(t, rigOptions{})
	a, b := r.twoWorlds()
	snap, err := r.c.Snapshot(context.Background(), a, admin, "good")
	if err != nil {
		t.Fatal(err)
	}
	r.start(a)
	r.game.SetCrashLoop(ContainerName(a), true)
	r.waitState(a, StateCrashLooping)
	eventually(t, func() bool { return r.container(a).Status == "exited" }, "the guard's stop to hold")
	r.game.SetCrashLoop(ContainerName(a), false)
	if err := r.switchWorlds(a, b); err != nil {
		t.Fatalf("switch: %v", err)
	}
	creates := len(r.calls("POST /containers/create"))
	r.restore(a, snap.Name)
	time.Sleep(100 * time.Millisecond) // several polls
	if n := len(r.calls("POST /containers/create")); n != creates {
		t.Errorf("the restore of a world that is not active started it: %d creates, want %d", n, creates)
	}
}
