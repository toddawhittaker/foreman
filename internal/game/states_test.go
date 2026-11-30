package game

import "testing"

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
		// Docker may run it again until the crash-loop stop holds (SPEC 8.9).
		StateCrashLooping: {true, false, true},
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
// running the game between crashes. The game shows as crash-looping, and
// counts as one whose container may be up: a restore stops it first, Force
// stop is offered, and Settings writes none of the files the game keeps.
func TestCrashLoopingGameStillUpCountsAsUp(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Loop still up")
	r.start(id)
	cid := r.container(id).ID
	r.game.Daemon().SetCallFailure("POST", "stop", 500, "daemon busy")
	r.game.SetCrashLoop(ContainerName(id), true)
	r.waitState(id, StateCrashLooping)
	eventually(t, func() bool { return len(r.calls("POST /containers/"+cid+"/stop")) > 0 }, "a refused crash-loop stop")
	eventually(t, func() bool { return r.c.ContainerUp(id) }, "the controller to see the container up")
	st := r.c.Status(id).State
	if st != StateCrashLooping {
		t.Fatalf("state %s, want %s", st, StateCrashLooping)
	}
	if !MayBeUp(st) || !MayForceStop(st) {
		t.Errorf("a crash-looping game Docker still runs reads as not up: MayBeUp %t, MayForceStop %t", MayBeUp(st), MayForceStop(st))
	}
	if EditsGoLive(st) || !CrashedContainerUp(st, r.c.ContainerUp(id)) {
		t.Errorf("Settings would write a file the game may keep: EditsGoLive %t, CrashedContainerUp %t",
			EditsGoLive(st), CrashedContainerUp(st, r.c.ContainerUp(id)))
	}
}
