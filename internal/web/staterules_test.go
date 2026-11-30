package web

import (
	"strings"
	"testing"
	"time"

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

// SPEC 8.3, 7.1: a crashed game's container may be up again at any moment,
// so the Settings tab sends ban list changes to the game and never offers
// to write the file the game keeps.
func TestSettingsTreatsACrashedGameAsLive(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startRunning()
	g.fake.HoldRestarts(game.ContainerName(id), true)
	if err := g.fake.Crash(game.ContainerName(id), 1, false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for g.ctrl.Status(id).State != game.StateCrashed {
		if time.Now().After(deadline) {
			t.Fatalf("the game never showed as crashed, but %s", g.ctrl.Status(id).State)
		}
		time.Sleep(20 * time.Millisecond)
	}
	page := g.get(settingsPath(id))
	if strings.Contains(page, `<fieldset id="settings-bans"`) {
		t.Errorf("the ban list of a crashed game is offered as a file edit:\n%s", page)
	}
	if !strings.Contains(page, `<section class="panel setting-row" id="settings-bans"`) {
		t.Errorf("the ban list of a crashed game is not shown as live:\n%s", page)
	}
}
