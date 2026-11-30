package game

import "testing"

// Each rule answers for every state the game can be in, so a state added
// later fails here until someone decides its row.
func TestStateRules(t *testing.T) {
	type row struct{ mayBeUp, mayForceStop, editsGoLive bool }
	want := map[State]row{
		StateStopped:      {false, false, false},
		StateStarting:     {true, true, true},
		StateRunning:      {true, true, true},
		StateStopping:     {true, true, false},
		StateCrashed:      {true, true, true}, // its container may be up again at any moment
		StateCrashLooping: {false, false, false},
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
		got := row{MayBeUp(s), MayForceStop(s), EditsGoLive(s)}
		if got != w {
			t.Errorf("%s: MayBeUp, MayForceStop, EditsGoLive = %v, want %v", s, got, w)
		}
	}
}
