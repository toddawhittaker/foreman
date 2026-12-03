package web

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/releases"
	"github.com/toddawhittaker/foreman/internal/world"
)

// t5VersionRig is an update rig with an admin token's MCP session.
func t5VersionRig(t *testing.T) (*gameRig, *mcp.ClientSession) {
	t.Helper()
	g := newUpdateRig(t, &fakeReleases{versions: []string{"2.0.77", oldVersion, newVersion}, latest: releases.Latest{Stable: newVersion}})
	u, _, err := g.store.UserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	turnMCPOn(t, g.harness)
	secret, _ := apiToken(t, g.harness, u, "Claude", auth.ScopeAdmin)
	return g, mcpConnect(t, g.url, secret)
}

// SPEC 21.7, 10.7: list_game_versions lists the image versions, only newer
// ones for a world, and what a rollback would go back to.
func TestMCPListGameVersions(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	res, out := call(t, cs, "list_game_versions", map[string]any{})
	if res.IsError || asJSON(out["versions"]) != `["2.0.77","2.1.24","2.1.25"]` || out["stable"] != newVersion {
		t.Errorf("all: %s %s", resultText(res), asJSON(out))
	}
	res, out = call(t, cs, "list_game_versions", map[string]any{"world_id": id})
	if res.IsError || asJSON(out["versions"]) != `["2.1.25"]` || out["current_version"] != oldVersion || out["rollback_to"] != nil {
		t.Errorf("for a world: %s %s", resultText(res), asJSON(out))
	}
}

// SPEC 21.8, 10.3, 10.4, 12.9: an update and its rollback each change
// nothing on the first call, act on the second, take the pages' snapshots
// and are audited with the token's name.
func TestMCPUpdateAndRollback(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	save := g.readSave(id)
	args := map[string]any{"world_id": id, "version": newVersion}

	tree, audits := dataDigest(t, g.worlds.Dirs()), len(g.audit())
	res, out := call(t, cs, "update_game_version", args)
	wantDataUnchanged(t, g, "the update preview", tree, audits)
	if res.IsError || out["done"] != false || out["snapshot"] != world.LabelBeforeUpdate || out["confirm_code"] == "" ||
		!strings.Contains(asJSON(out["will"]), "Set the world's game version to the new one.") {
		t.Fatalf("update preview: %s %s", resultText(res), asJSON(out))
	}
	g.wantUnchanged("the update preview", id, oldVersion, save, 0)

	_, res, out = confirmCall(t, cs, "update_game_version", args)
	if res.IsError || out["done"] != true || out["finished"] != true {
		t.Fatalf("update: %s %s", resultText(res), asJSON(out))
	}
	if g.version(id) != newVersion || len(g.auditByToken(game.AuditUpdate)) != 1 {
		t.Errorf("after update: %s %+v", g.version(id), g.audit())
	}
	if !strings.Contains(asJSON(out["snapshots_taken"]), world.LabelBeforeUpdate) {
		t.Errorf("update snapshots: %s", asJSON(out))
	}

	tree, audits = dataDigest(t, g.worlds.Dirs()), len(g.audit())
	res, out = call(t, cs, "rollback_game_version", map[string]any{"world_id": id})
	wantDataUnchanged(t, g, "the rollback preview", tree, audits)
	if res.IsError || out["snapshot"] != world.LabelBeforeRestore || out["confirm_code"] == "" {
		t.Fatalf("rollback preview: %s %s", resultText(res), asJSON(out))
	}
	_, res, out = confirmCall(t, cs, "rollback_game_version", map[string]any{"world_id": id})
	if res.IsError || out["done"] != true || out["finished"] != true {
		t.Fatalf("rollback: %s %s", resultText(res), asJSON(out))
	}
	if g.version(id) != oldVersion || len(g.auditByToken(game.AuditRollback)) != 1 {
		t.Errorf("after rollback: %s %+v", g.version(id), g.audit())
	}
}

// SPEC 10.3, 10.4: refused for the reasons the pages refuse.
func TestMCPVersionRefusals(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	tree, audits := dataDigest(t, g.worlds.Dirs()), len(g.audit())
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"update_game_version", map[string]any{"world_id": id, "version": oldVersion}, inEnglish(i18n.M("server.error.version_not_newer"))},
		{"update_game_version", map[string]any{"world_id": id, "version": "9.9"}, ""},
		{"update_game_version", map[string]any{"version": newVersion}, "world_id"},
		{"rollback_game_version", map[string]any{"world_id": id}, inEnglish(i18n.M("server.error.no_rollback"))},
	} {
		res, _ := call(t, cs, c.tool, c.args)
		if !res.IsError || !strings.Contains(resultText(res), c.want) {
			t.Errorf("%s %v: %s, want %q", c.tool, c.args, resultText(res), c.want)
		}
	}
	wantDataUnchanged(t, g, "the refusals", tree, audits)
}

// SPEC 21.8: an update confirmed after the game started is
// refused with a fresh preview and code.
func TestMCPUpdateMoved(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	args := map[string]any{"world_id": id, "version": newVersion}
	code := askCode(t, cs, "update_game_version", args)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	deadline := time.Now().Add(15 * time.Second)
	for !game.IsRunning(g.ctrl.Status(id).State) {
		if time.Now().After(deadline) {
			t.Fatal("the game did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	res, out := call(t, cs, "update_game_version", withCode(args, code))
	if !res.IsError || !strings.Contains(resultText(res), "changed since the preview") || out["confirm_code"] == "" || out["confirm_code"] == code {
		t.Fatalf("moved: %s %s", resultText(res), asJSON(out))
	}
	if g.version(id) != oldVersion || g.hasAudit(game.AuditUpdate) {
		t.Error("the refused confirm updated the world")
	}
}

// SPEC 21.8: the update and rollback previews' sentences appear on the
// UI's confirm pages built from the same page structs.
func TestMCPVersionPreviewParity(t *testing.T) {
	sum := world.Summary{ID: "w1", Name: "Base", GameVersion: oldVersion}
	for _, running := range []bool{false, true} {
		up := UpdatePage{World: sum, Target: newVersion, Running: running, CountdownForm: CountdownForm{Countdown: "60"}}
		wantWill(t, inEnglishAll(up.Will()), pageText(t, up))
		rb := RollbackPage{World: sum, Running: running, Version: "2.0.77", CountdownForm: CountdownForm{Countdown: "60"},
			Snapshot: world.Snapshot{Name: "s1", Label: world.LabelBeforeUpdate, Reason: world.ReasonGameUpdate, TakenAt: time.Date(2026, 11, 17, 9, 30, 0, 0, time.UTC)}}
		wantWill(t, inEnglishAll(rb.Will()), pageText(t, rb))
	}
}

// SPEC 14.19: a confirm call refused by a check still spends its code.
func TestMCPUpdateRefusedConfirmSpendsCode(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	args := map[string]any{"world_id": id, "version": newVersion}
	code := askCode(t, cs, "update_game_version", args)
	// The page updates the world first, so the confirm's version check fails.
	g.updateStopped(id, newVersion)
	want := inEnglish(i18n.M("server.error.version_not_newer"))
	if res, _ := call(t, cs, "update_game_version", withCode(args, code)); !res.IsError || !strings.Contains(resultText(res), want) {
		t.Fatalf("first confirm: %s", resultText(res))
	}
	if res, _ := call(t, cs, "update_game_version", withCode(args, code)); !res.IsError || !strings.Contains(resultText(res), errConfirmRefused.Error()) {
		t.Errorf("the code was not spent: %s", resultText(res))
	}
}

// SPEC 10.3: a stopped world's update ignores the countdown, as the page does.
func TestMCPUpdateStoppedIgnoresCountdown(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	res, out := call(t, cs, "update_game_version", map[string]any{"world_id": id, "version": newVersion, "countdown_seconds": 999})
	if res.IsError || out["confirm_code"] == "" {
		t.Errorf("stopped world with a bad countdown: %s %s", resultText(res), asJSON(out))
	}
}

// wantCodeSpentAfterVanish deletes a world after a preview and checks the
// confirm is refused for the missing world, then that the code is gone
// (SPEC 14.19: any use spends it, whatever else is refused).
func wantCodeSpentAfterVanish(t *testing.T, g *gameRig, cs *mcp.ClientSession, tool, id, name string, args map[string]any, code string) {
	t.Helper()
	if err := g.worlds.Delete(context.Background(), id, name, "alice"); err != nil {
		t.Fatal(err)
	}
	res, _ := call(t, cs, tool, withCode(args, code))
	if !res.IsError || strings.Contains(resultText(res), errConfirmRefused.Error()) {
		t.Fatalf("%s confirm for a vanished world: %s", tool, resultText(res))
	}
	if res, _ := call(t, cs, tool, withCode(args, code)); !res.IsError || !strings.Contains(resultText(res), errConfirmRefused.Error()) {
		t.Errorf("%s: the code was not spent by the refused confirm: %s", tool, resultText(res))
	}
}

// SPEC 14.19: a confirm refused because the world vanished still spends
// its code, for each tool that names a world.
func TestMCPVersionAndSettingsConfirmSpendsCodeWhenWorldVanishes(t *testing.T) {
	g, cs := t5VersionRig(t)
	g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)

	up := g.newWorld("Update me", fixtureNoSA, false)
	upArgs := map[string]any{"world_id": up, "version": newVersion}
	wantCodeSpentAfterVanish(t, g, cs, "update_game_version", up, "Update me", upArgs, askCode(t, cs, "update_game_version", upArgs))

	// Rollback needs an update behind it.
	rb := g.newWorld("Roll me", fixtureNoSA, false)
	if _, res, _ := confirmCall(t, cs, "update_game_version", map[string]any{"world_id": rb, "version": newVersion}); res.IsError {
		t.Fatalf("update before rollback: %s", resultText(res))
	}
	rbArgs := map[string]any{"world_id": rb}
	wantCodeSpentAfterVanish(t, g, cs, "rollback_game_version", rb, "Roll me", rbArgs, askCode(t, cs, "rollback_game_version", rbArgs))

	st := g.newWorld("Settings", fixtureNoSA, false)
	stArgs := map[string]any{"world_id": st, "settings": map[string]any{"max_players": 20}}
	wantCodeSpentAfterVanish(t, g, cs, "change_game_settings", st, "Settings", stArgs, askCode(t, cs, "change_game_settings", stArgs))
}

// SPEC 21.8: a player who joins a running world after an update or
// rollback preview moves its state, so the confirm returns a fresh preview
// that lists the player and changes nothing.
func TestMCPVersionToolsRefuseANewRoster(t *testing.T) {
	g, cs := t5VersionRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	g.startGame(id)
	args := map[string]any{"world_id": id, "version": newVersion, "countdown_seconds": 0}
	old := askCode(t, cs, "update_game_version", args)
	g.join(id, "carol")
	res, out := call(t, cs, "update_game_version", withCode(args, old))
	if fresh, _ := out[confirmCodeKey].(string); !res.IsError || fresh == "" || fresh == old || !strings.Contains(asJSON(out["untrusted_online"]), "carol") {
		t.Fatalf("update after a new player: %s %s", resultText(res), asJSON(out))
	}
	if g.version(id) != oldVersion || g.hasAudit(game.AuditUpdate) {
		t.Fatalf("the refused update changed the world: %s", g.version(id))
	}

	if err := g.fake.Leave(game.ContainerName(id), "carol"); err != nil {
		t.Fatal(err)
	}
	_, res, out = confirmCall(t, cs, "update_game_version", args)
	if res.IsError || out["finished"] != true {
		t.Fatalf("update: %s %s", resultText(res), asJSON(out))
	}
	g.waitPage(running)
	back := map[string]any{"world_id": id, "countdown_seconds": 0}
	old = askCode(t, cs, "rollback_game_version", back)
	g.join(id, "dave")
	res, out = call(t, cs, "rollback_game_version", withCode(back, old))
	if fresh, _ := out[confirmCodeKey].(string); !res.IsError || fresh == "" || fresh == old || !strings.Contains(asJSON(out["untrusted_online"]), "dave") {
		t.Fatalf("rollback after a new player: %s %s", resultText(res), asJSON(out))
	}
	if g.version(id) != newVersion || g.hasAudit(game.AuditRollback) {
		t.Errorf("the refused rollback changed the world: %s", g.version(id))
	}
}
