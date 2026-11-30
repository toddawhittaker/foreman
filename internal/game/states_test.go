package game

import (
	"context"
	"errors"
	"testing"
)

// Each rule answers for every state the game can be in, so a state added
// later fails here until someone decides its row.
func TestStateRules(t *testing.T) {
	// filesHeld is CrashedContainerUp with the container up; with none up
	// it is false in every state.
	type row struct{ mayBeUp, editsGoLive, filesHeld bool }
	want := map[State]row{
		StateStopped:  {false, false, false},
		StateStarting: {true, true, false},
		StateRunning:  {true, true, false},
		StateStopping: {true, false, false},
		// Its container may be up, but no game takes an edit.
		StateCrashed: {true, false, true},
		// The crash-loop stop held: no container is up, and until it holds
		// the game shows as crashed (SPEC 8.9).
		StateCrashLooping: {false, false, true},
		StateUnknown:      {false, false, false},
	}
	if len(want) != len(States) {
		t.Fatalf("the table has %d states, the game %d", len(want), len(States))
	}
	for _, s := range States {
		w, ok := want[s]
		if !ok {
			t.Errorf("no row for %s", s)
			continue
		}
		got := row{MayBeUp(s), EditsGoLive(s), CrashedContainerUp(s, true)}
		if got != w {
			t.Errorf("%s: MayBeUp, EditsGoLive, CrashedContainerUp = %v, want %v", s, got, w)
		}
		if MayForceStop(s) != MayBeUp(s) {
			t.Errorf("%s: MayForceStop %t, MayBeUp %t", s, MayForceStop(s), MayBeUp(s))
		}
		if CrashedContainerUp(s, false) {
			t.Errorf("%s: CrashedContainerUp with no container up", s)
		}
	}
}

// SPEC 8.9, 6.5, 7.7, 8.3: while Docker refuses the crash-loop stop it keeps
// running the game between crashes. Until the stop holds the game shows as
// crashed, and counts as one whose container may be up: a restore stops it
// first, Force stop is offered, and Settings writes none of the files the
// game keeps.
func TestCrashLoopingGameStillUpCountsAsUp(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Loop still up")
	r.start(id)
	cid := r.container(id).ID
	r.game.Daemon().SetCallFailure("POST", "stop", 500, "daemon busy")
	r.game.SetCrashLoop(ContainerName(id), true)
	eventually(t, func() bool { return len(r.calls("POST /containers/"+cid+"/stop")) > 0 }, "a refused crash-loop stop")
	eventually(t, func() bool { return r.c.ContainerUp(id) }, "the controller to see the container up")
	st := r.c.Status(id).State
	if st != StateCrashed {
		t.Fatalf("state %s, want %s until the crash-loop stop holds", st, StateCrashed)
	}
	if !MayBeUp(st) || !MayForceStop(st) {
		t.Errorf("a crash-looping game Docker still runs reads as not up: MayBeUp %t, MayForceStop %t", MayBeUp(st), MayForceStop(st))
	}
	if EditsGoLive(st) || !CrashedContainerUp(st, r.c.ContainerUp(id)) {
		t.Errorf("Settings would write a file the game may keep: EditsGoLive %t, CrashedContainerUp %t",
			EditsGoLive(st), CrashedContainerUp(st, r.c.ContainerUp(id)))
	}
	plan, err := r.c.PlanSwitch(context.Background(), id, r.newWorld("Loop switch target"))
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Running {
		t.Error("a switch would not stop the crash-looping game Docker still runs")
	}
}

// SPEC 8.9, 6.5, 7.7: once the crash-loop stop holds, no container is up and
// Docker does not run it again. The game shows as crash-looping and does not
// count as up: Force stop is not offered, a restore does not say it runs,
// and a switch has no game to stop.
func TestCrashLoopStopHeldIsNotUp(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Loop held")
	r.start(id)
	r.game.SetCrashLoop(ContainerName(id), true)
	r.waitState(id, StateCrashLooping)
	eventually(t, func() bool { return r.containerStatus(id) == "exited" && !r.c.ContainerUp(id) }, "the crash-loop stop to hold")
	st := r.c.Status(id).State
	if st != StateCrashLooping {
		t.Fatalf("state %s, want %s", st, StateCrashLooping)
	}
	if MayBeUp(st) || MayForceStop(st) {
		t.Errorf("a crash-looping game whose stop held reads as up: MayBeUp %t, MayForceStop %t", MayBeUp(st), MayForceStop(st))
	}
	if err := r.c.ForceStop(context.Background(), id, admin); !errors.Is(err, ErrNotRunning) {
		t.Errorf("ForceStop = %v, want ErrNotRunning: there is nothing to kill", err)
	}
	plan, err := r.c.PlanSwitch(context.Background(), id, r.newWorld("Held switch target"))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Running {
		t.Error("a switch would stop a game whose crash-loop stop held")
	}
}

// SPEC 7.9, 8.9: a switch from a crash-looping game that Docker still runs,
// because it refuses the stop, stops that game first; when the stop fails
// the switch fails and the active world stays.
func TestSwitchFromACrashLoopDockerStillRunsStopsItFirst(t *testing.T) {
	r := newRig(t, rigOptions{})
	a, b := r.twoWorlds()
	r.start(a)
	cid := r.container(a).ID
	r.game.Daemon().SetCallFailure("POST", "stop", 500, "daemon busy")
	r.game.SetCrashLoop(ContainerName(a), true)
	eventually(t, func() bool { return len(r.calls("POST /containers/"+cid+"/stop")) > 0 }, "a refused crash-loop stop")
	eventually(t, func() bool { return r.c.Status(a).State == StateCrashed }, "the game to show as crashed")
	before := len(r.calls("POST /containers/" + cid + "/stop"))
	err := r.c.Switch(context.Background(), a, b, admin, StopOptions{}, StartOptions{}, false)
	if err == nil {
		t.Fatal("the switch went on although the game it stops could not be stopped")
	}
	if len(r.calls("POST /containers/"+cid+"/stop")) == before {
		t.Error("the switch did not try to stop the game first")
	}
	if got := r.active(); got != a {
		t.Errorf("active world %q after the failed switch, want %q", got, a)
	}
}
