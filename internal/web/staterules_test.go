package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 7.5, 7.7: the Server page offers Stop to a game a stop would stop,
// and Force stop to any game whose container may be up.
func TestServerPageStopButtonsPerState(t *testing.T) {
	want := map[game.State]struct{ stop, force bool }{
		game.StateStopped:  {false, false},
		game.StateStarting: {false, true},
		game.StateRunning:  {true, true},
		game.StateStopping: {false, true},
		game.StateCrashed:  {true, true},
		// Shown only once the crash-loop stop held, so no container is up;
		// until then the game shows as crashed (SPEC 8.9).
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

// startBanned starts a world whose ban list holds bob and waits until it
// is in game.
func (g *gameRig) startBanned() string {
	g.t.Helper()
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.writeConfig(id, world.ServerBanListFile, `[{"username": "bob", "reason": "griefing"}]`)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	g.waitCommand(id, "/time")
	return id
}

// waitCrashed waits until the controller shows the world's game as crashed.
func (g *gameRig) waitCrashed(id string) {
	g.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for g.ctrl.Status(id).State != game.StateCrashed {
		if time.Now().After(deadline) {
			g.t.Fatalf("the game never showed as crashed, but %s", g.ctrl.Status(id).State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const (
	liveBans       = `<section class="panel setting-row" id="settings-bans"`
	fileBans       = `<fieldset id="settings-bans"`
	restartingNote = "The game is restarting after a crash. Its settings can be changed once it is running."
)

// SPEC 8.3, 11: a crashed game whose container has exited has no game to
// take a change, so the Settings tab edits the ban list's file, and the
// save writes it.
func TestSettingsOfACrashedGameWithNoContainerEditTheFile(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startBanned()
	g.fake.Daemon().Exit(game.ContainerName(id), 1, false)
	g.waitCrashed(id)
	page := g.get(settingsPath(id))
	if strings.Contains(page, liveBans) || !strings.Contains(page, fileBans) || strings.Contains(page, restartingNote) {
		t.Fatalf("the ban list of a crashed game with no container is not a file edit:\n%s", page)
	}
	form := formValues(t, page)
	form.Set("bans", "")
	rep := g.post(settingsPath(id), form)
	if !strings.Contains(rep.body, "Write <code>server-banlist.json</code>") {
		t.Fatalf("the preview does not write the ban list:\n%s", rep.body)
	}
	conf := g.post(settingsPath(id)+"/confirm", url.Values{"token": {tokenOf(t, rep.body)}})
	if conf.StatusCode != http.StatusSeeOther {
		t.Fatalf("confirm %d\n%s", conf.StatusCode, conf.body)
	}
	cfg, err := g.worlds.ReadConfig(id, world.ServerBanListFile)
	if err != nil || strings.Contains(string(cfg.Data), "bob") {
		t.Errorf("bob is still in the ban file: %q %v", cfg.Data, err)
	}
	if slices.Contains(g.commands(id), "/unban bob") {
		t.Error("the unban was sent to a game that is not there")
	}
}

// SPEC 8.3, 7.6: while Docker restarts a crashed game its container is up
// but no game takes a change, and a file written now is one the game may
// keep, so the Settings tab says so and offers no edit.
func TestSettingsOfACrashedGameBeingRestartedOfferNoEdit(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startBanned()
	g.fake.HoldRestarts(game.ContainerName(id), true)
	if err := g.fake.Crash(game.ContainerName(id), 1, false); err != nil {
		t.Fatal(err)
	}
	g.waitCrashed(id)
	if s := g.containerStatus(id); s != "restarting" {
		t.Fatalf("the container is %q, not restarting", s)
	}
	// The controller learns of the restart from its monitor, a moment after
	// Docker reports it; the page asks the controller.
	for deadline := time.Now().Add(10 * time.Second); !g.ctrl.ContainerUp(id); {
		if time.Now().After(deadline) {
			t.Fatal("the controller never saw the container up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	page := g.get(settingsPath(id))
	if !strings.Contains(page, `<strong>Note:</strong> `+restartingNote) {
		t.Errorf("no note that the game is restarting:\n%s", page)
	}
	if strings.Contains(page, liveBans) || strings.Contains(page, "Save settings") || strings.Contains(page, `action="`+playerPath(id, "unban")) || strings.Contains(page, `action="`+playerPath(id, "ban")) {
		t.Errorf("the page of a game being restarted offers an edit:\n%s", page)
	}
	form := formValues(t, page)
	form.Set("bans", "")
	if rep := g.post(settingsPath(id), form); rep.StatusCode != http.StatusConflict || !strings.Contains(rep.body, restartingNote) {
		t.Errorf("a posted edit got %d:\n%s", rep.StatusCode, rep.body)
	}
	if cfg, err := g.worlds.ReadConfig(id, world.ServerBanListFile); err != nil || !strings.Contains(string(cfg.Data), "bob") {
		t.Errorf("the ban file changed: %q %v", cfg.Data, err)
	}
}

// SPEC 8.3, 8.9: while Docker refuses the crash-loop stop it runs the game
// again between crashes, so the Settings tab of a crash-looping game whose
// container is up offers no edit, as for a crashed one being restarted.
// Until the stop holds the game shows as crashed, and Force stop is offered.
func TestSettingsOfACrashLoopingGameStillUpOfferNoEdit(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startBanned()
	cid := g.fake.State().Containers[0].ID
	g.fake.Daemon().SetCallFailure("POST", "stop", 500, "daemon busy")
	g.fake.SetCrashLoop(game.ContainerName(id), true)
	refused := func() bool {
		for _, c := range g.fake.Daemon().Calls() {
			if c.Method == http.MethodPost && c.Path == "/containers/"+cid+"/stop" {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); !refused() || g.ctrl.Status(id).State != game.StateCrashed || !g.ctrl.ContainerUp(id); {
		if time.Now().After(deadline) {
			t.Fatalf("the game never showed as crashed with its container up after a refused crash-loop stop, but %s", g.ctrl.Status(id).State)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !game.MayForceStop(g.ctrl.Status(id).State) {
		t.Error("Force stop is not offered for a crash-looping game Docker still runs")
	}
	page := g.get(settingsPath(id))
	if !strings.Contains(page, `<strong>Note:</strong> `+restartingNote) || strings.Contains(page, "Save settings") {
		t.Errorf("the page of a crash-looping game still up offers an edit:\n%s", page)
	}
	form := formValues(t, page)
	form.Set("bans", "")
	if rep := g.post(settingsPath(id), form); rep.StatusCode != http.StatusConflict {
		t.Errorf("a posted edit got %d:\n%s", rep.StatusCode, rep.body)
	}
	if cfg, err := g.worlds.ReadConfig(id, world.ServerBanListFile); err != nil || !strings.Contains(string(cfg.Data), "bob") {
		t.Errorf("the ban file changed: %q %v", cfg.Data, err)
	}
}

// SPEC 8.3: a running game keeps its ban list, so the Settings tab shows it
// live and an unban goes to the game.
func TestSettingsOfARunningGameGoLive(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startBanned()
	set := settingsPath(id)
	page := g.get(set)
	if !strings.Contains(page, liveBans) || strings.Contains(page, fileBans) {
		t.Fatalf("the ban list of a running game is not live:\n%s", page)
	}
	g.wantRedirectTo(set, g.post(playerPath(id, "unban"), url.Values{"name": {"bob"}, "return": {set}}))
	g.waitCommand(id, "/unban bob")
}
