//go:build game

package game

// A bad mod update undone, against the real 2.1 game (SPEC 19.3, 9.3, 9.4,
// 6.5): the made-up probe mod is installed at 1.0.0 and the game reaches
// InGame; an update to 1.0.1, whose data.lua raises an error, takes its
// "Before mod change" snapshot and its start fails with a mod-error reason;
// the restore of that snapshot, the one the Server page's Undo asks for
// (handleRestore calls Controller.Restore), brings back 1.0.0 and the save
// from before the update, and the game reaches InGame again. The mod portal
// is the in-memory fake, so nothing touches the network and the game never
// talks to it. Run by `make test-game`, never by `make verify`.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/mods"
)

// badUpdateMark is what the test stores in the running game before the
// update, so a later run can tell which save it loaded.
const badUpdateMark = "foreman-badupdate-before"

func TestRealGameBadModUpdateUndone(t *testing.T) {
	const version, fixture = "2.1.24", "2.1.24-no-space-age.zip"
	e := newGameEnv(t)
	e.requireImage(t, ImageRef(version))
	ctx := context.Background()
	c, _ := e.controller(t)
	fetch := newFetcher()
	c.SetModFetcher(fetch)
	stopOpts := StopOptions{Countdown: 2 * time.Second}
	good := probePortal(t, fetch, version, "1.0.0")
	bad := probePortal(t, fetch, version, "1.0.0", "1.0.1")
	// 1.0.1 is the probe mod with a data stage that raises an error.
	fetch.files[probeFile("1.0.1")] = zipOfFiles(t, probeMod, "1.0.1", map[string]string{
		"info.json": `{"name":"` + probeMod + `","version":"1.0.1","title":"Foreman probe",` +
			`"author":"foreman tests","factorio_version":"` + probeLine(version) + `"}`,
		"data.lua": `error("deliberate failure in the bad update")` + "\n",
	})
	id := e.newWorld(t, "2.1", version, "badupdate", fixture, map[string]time.Duration{"main.zip": time.Hour})
	apply := func(op ModOp) error {
		t.Helper()
		return c.ApplyMods(ctx, id, admin, op, stopOpts)
	}
	rcon := func(cmd string) string {
		t.Helper()
		_, reply, err := c.Console(ctx, id, admin, cmd, cmd)
		if err != nil {
			t.Fatalf("RCON %q: %v", cmd, err)
		}
		return strings.TrimSpace(reply)
	}

	// 1.0.0 installed on the stopped world, then started.
	op, _ := e.planOp(t, good, id, mods.Request{Kind: mods.KindInstall, Names: []string{probeMod}}, false, false)
	if err := apply(op); err != nil {
		t.Fatalf("install 1.0.0: %v", err)
	}
	if err := c.Start(ctx, id, admin, StartOptions{}); err != nil {
		t.Fatalf("start on 1.0.0: %v", err)
	}
	e.requireBackInGame(t, c, id, version, time.Time{})
	if !anyLineHas(currentRun(c, id), probeLoaded("1.0.0")) {
		t.Fatalf("the game did not load %s 1.0.0; mods %s", probeMod, e.modsSummary(t, id))
	}
	// The mark goes into the game's state, so the save the update's stop
	// writes holds it.
	// The game's first Lua command may only warn that it disables
	// achievements, so the mark is set until it reads back.
	for range 2 {
		t.Logf("setting the mark: %q", rcon(`/silent-command storage.foreman_badupdate = "`+badUpdateMark+`"`))
		if rcon(`/silent-command rcon.print(storage.foreman_badupdate or "none")`) == badUpdateMark {
			break
		}
	}
	if got := rcon(`/silent-command rcon.print(storage.foreman_badupdate or "none")`); got != badUpdateMark {
		t.Fatalf("the mark reads back %q, want %q", got, badUpdateMark)
	}
	before := e.modsSummary(t, id)
	snaps := len(e.modsSnapshots(t, id))

	// The update stops the running game, which saves it, takes its snapshot
	// and fails the start on the mod's error.
	op, _ = e.planOp(t, bad, id, mods.Request{Kind: mods.KindUpdate, Names: []string{probeMod}}, true, false)
	began := time.Now()
	err := apply(op)
	t.Logf("TIMING the bad update: %s", time.Since(began).Round(100*time.Millisecond))
	var se *StartError
	if !errors.As(err, &se) {
		t.Fatalf("the update to 1.0.1 gave %v, want a failed start", err)
	}
	t.Logf("the update's start failed: %v (kind %q)", err, se.Reason.Kind)
	if se.Reason.Kind != crashreasons.ModError {
		t.Fatalf("the failed start's reason is %q, want %q", se.Reason.Kind, crashreasons.ModError)
	}
	// The failed start's container is left to Docker's restart policy, so
	// the game crashes again until the crash-loop guard stops it. Undo is
	// clicked only then, the case where nothing else would start the game
	// again (SPEC 8.9).
	began = time.Now()
	deadline := began.Add(5 * time.Minute)
	for c.Status(id).State != StateCrashLooping {
		if time.Now().After(deadline) {
			st := c.Status(id)
			t.Fatalf("the crash-loop guard did not stop the world within 5 minutes; it is %s (%s)", st.State, st.Reason)
		}
		time.Sleep(time.Second)
	}
	t.Logf("TIMING the crash-loop stop: %s", time.Since(began).Round(100*time.Millisecond))
	if zips := e.zipsInMods(t, id); !slices.Equal(zips, []string{probeFile("1.0.1")}) {
		t.Fatalf("after the update the mods folder holds %v, want only %s", zips, probeFile("1.0.1"))
	}
	list := e.modsSnapshots(t, id)
	if len(list) != snaps+1 {
		t.Fatalf("%d \"Before mod change\" snapshots after the update, want %d", len(list), snaps+1)
	}
	undo := list[len(list)-1]
	if !snapshotHas(undo, "mods/"+probeFile("1.0.0")) || snapshotHas(undo, "mods/"+probeFile("1.0.1")) || !snapshotHas(undo, "saves/main.zip") {
		t.Fatalf("the update's snapshot should hold 1.0.0 and the save from before the update: %+v", undo.Files)
	}
	preUpdateSave := e.manifestHash(t, undo, "main.zip")

	// Undo: the restore the Server page's Undo link confirms.
	// A stopped world has no start time, so the run the restore starts must
	// begin after the click.
	began = time.Now()
	prev := began
	if _, err := c.Restore(ctx, id, admin, undo.Name, stopOpts); err != nil {
		t.Fatalf("restore %s: %v", undo.Name, err)
	}
	t.Logf("TIMING the undo: %s", time.Since(began).Round(100*time.Millisecond))
	if got := e.modsSummary(t, id); got != before {
		t.Fatalf("after undo the mods are %q, want %q", got, before)
	}
	if zips := e.zipsInMods(t, id); !slices.Equal(zips, []string{probeFile("1.0.0")}) {
		t.Fatalf("after undo the mods folder holds %v, want only %s", zips, probeFile("1.0.0"))
	}
	if got := e.liveSaveHash(t, id, "main.zip"); got != preUpdateSave {
		t.Fatalf("after undo main.zip is %s, want the save from before the update %s", got, preUpdateSave)
	}

	// The guard stopped the world, so the restore starts it again: the one
	// click brings the world back in game on 1.0.0, with no start of its
	// own.
	e.requireBackInGame(t, c, id, version, prev)
	if !anyLineHas(currentRun(c, id), probeLoaded("1.0.0")) {
		t.Fatalf("after undo the game did not load %s 1.0.0; mods %s", probeMod, e.modsSummary(t, id))
	}
	if anyLineHas(currentRun(c, id), "deliberate failure in the bad update") {
		t.Fatal("after undo the game still ran the bad update's data stage")
	}
	if got := rcon(`/silent-command rcon.print(storage.foreman_badupdate or "none")`); got != badUpdateMark {
		t.Fatalf("after undo the game's mark is %q, want %q from the save before the update", got, badUpdateMark)
	}
	if err := c.Stop(ctx, id, admin, stopOpts); err != nil {
		t.Fatalf("stop: %v", err)
	}
}
