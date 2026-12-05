package web

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 19.3, 9.3, 9.4, 6.5: a bad mod change is undone in one click. On a
// running world a mod change whose start fails leaves the Server page's
// failure box with Undo, linked to the restore of the newest "Before mod
// change" snapshot; posting that restore brings the old mods back and the
// game starts again.
func TestFailedModChangeStartIsUndoneFromTheFailureBox(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("beta", "1.0.0")
	id := g.world20("Base", "alpha_1.0.0")
	oldMods := func() []string {
		t.Helper()
		list, err := os.ReadDir(g.modsDir(id))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range list {
			// The game's own start writes mod-list.json; the zips are the set.
			if strings.HasSuffix(e.Name(), ".zip") {
				names = append(names, e.Name())
			}
		}
		slices.Sort(names)
		return names
	}
	was := oldMods()
	if !slices.Contains(was, "alpha_1.0.0.zip") || slices.Contains(was, "beta_1.0.0.zip") {
		t.Fatalf("the old mod set is %v", was)
	}
	g.startGame(id)

	// 1. A mod change on the running world, whose start fails.
	_, body := g.getStatus(kindPlanPath(id, mods.KindInstall, "beta"))
	v := planValues(t, body)
	v.Set("countdown", "0")
	// The start fails as a bad mod's does: the new game cannot load its save
	// and crashes, and Docker's restart policy loops until Foreman stops it.
	// The fake's crash loop applies to every start of the container, and
	// turning it on would crash the running game first, so it is turned on
	// once the old game is gone.
	name := game.ContainerName(id)
	armed := make(chan struct{})
	go func() {
		defer close(armed)
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Microsecond) {
			down := false
			for _, c := range g.fake.Daemon().Containers() {
				if c.Name == name && c.Status == "running" {
					down = false
					break
				}
				down = down || c.Name == name
			}
			if down {
				g.fake.SetCrashLoop(name, true)
				return
			}
		}
	}()
	g.wantRedirectTo(PathServerResult, g.post(modsPath(id)+"/plan", v))
	err := g.waitResult(id, game.AuditMods)
	<-armed
	if err == nil {
		t.Fatal("the mod change's start did not fail")
	}
	if !slices.Contains(oldMods(), "beta_1.0.0.zip") {
		t.Fatalf("the mod change did not apply: %v", oldMods())
	}
	if g.modSnapshots(id) != 1 {
		t.Fatalf("%d \"Before mod change\" snapshots, want 1", g.modSnapshots(id))
	}

	// 2. The Server page's failure box links the newest such snapshot.
	list, err := g.worlds.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	var snap world.Snapshot
	for _, s := range list {
		if s.Reason == world.ReasonMods && s.TakenAt.After(snap.TakenAt) {
			snap = s
		}
	}
	if snap.Name == "" {
		t.Fatalf("no mod snapshot in %+v", list)
	}
	undo := withReturn(restorePath(id, snap.Name), PathServer)
	page := g.get(PathServer)
	g.wantContains("failed mod change", page, `id="act-undo-failed"`, `href="`+strings.ReplaceAll(undo, "&", "&amp;")+`"`)

	// 3. Post the restore as the confirmation page does. The bad mod is
	// what made the game crash; the restore takes it away, which the fake
	// cannot tell, so its crash loop is turned off first.
	g.fake.SetCrashLoop(name, false)
	rep := g.post(restorePath(id, snap.Name), url.Values{"countdown": {"0"}})
	if rep.StatusCode >= 400 {
		t.Fatalf("the restore gave %d\n%s", rep.StatusCode, rep.body)
	}
	if err := g.waitResult(id, game.AuditRestore); err != nil {
		t.Fatalf("the restore failed: %v", err)
	}

	// 4. The mods are the old set again.
	if b, err := os.ReadFile(filepath.Join(g.modsDir(id), world.ModListFile)); err == nil && strings.Contains(string(b), "beta") {
		t.Errorf("after undo mod-list.json names beta:\n%s", b)
	}
	if got := oldMods(); !slices.Equal(got, was) {
		t.Errorf("after undo the mods are %v, want %v", got, was)
	}

	// 5. The game is started again.
	// R13: F2 makes restore start a crash-looped or guard-stopped world; if
	// this fails on a base without F2, the orchestrator skips it until then.
	deadline := time.Now().Add(10 * time.Second)
	for g.ctrl.Status(id).State != game.StateRunning {
		if time.Now().After(deadline) {
			t.Fatalf("after undo the world is %s, want running", g.ctrl.Status(id).State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
