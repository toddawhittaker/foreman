package web

import (
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 7.5, 7.7: the Server page offers Stop to a game a stop would stop,
// and Force stop to any game whose container may be up.
func TestServerPageStopButtonsPerState(t *testing.T) {
	want := map[game.State]struct{ stop, force bool }{
		game.StateStopped:      {false, false},
		game.StateStarting:     {false, true},
		game.StateRunning:      {true, true},
		game.StateStopping:     {false, true},
		game.StateCrashed:      {true, true},
		game.StateCrashLooping: {false, false},
		game.StateUnknown:      {false, false},
	}
	for _, s := range game.States {
		w, ok := want[s]
		if !ok {
			t.Errorf("no row for %s", s)
			continue
		}
		p := ServerPage{Status: game.Status{State: s}}
		if p.CanStop() != w.stop || p.CanForceStop() != w.force {
			t.Errorf("%s: CanStop %t CanForceStop %t, want %t %t", s, p.CanStop(), p.CanForceStop(), w.stop, w.force)
		}
	}
}
