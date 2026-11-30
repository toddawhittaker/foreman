package game

import "testing"

// Each rule answers for every state the game can be in, so a state added
// later fails here until someone decides its row.
func TestStateRules(t *testing.T) {
	type row struct{ mayBeUp, editsGoLive bool }
	want := map[State]row{
		StateStopped:      {false, false},
		StateStarting:     {true, true},
		StateRunning:      {true, true},
		StateStopping:     {true, false},
		StateCrashed:      {true, false}, // its container may be up, but no game takes an edit
		StateCrashLooping: {false, false},
		StateUnknown:      {false, false},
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
		got := row{MayBeUp(s), EditsGoLive(s)}
		if got != w {
			t.Errorf("%s: MayBeUp, EditsGoLive = %v, want %v", s, got, w)
		}
	}
}
