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
	"github.com/toddawhittaker/foreman/internal/world"
)

// Inert names that would stand out in any sentence Foreman writes.
const (
	inertWorld  = "Zq Inert World"
	inertPlayer = "Zqplayer"
)

// wantNoInert fails when Foreman's own words in a result, its text and the
// given trusted fields, hold the world's or the player's name.
func wantNoInert(t *testing.T, what string, res *mcp.CallToolResult, trusted ...any) {
	t.Helper()
	for _, s := range append([]any{resultText(res)}, trusted...) {
		if text := asJSON(s); strings.Contains(text, inertWorld) || strings.Contains(text, inertPlayer) {
			t.Errorf("%s: Foreman's own words hold a name: %s", what, text)
		}
	}
}

// SPEC 14.12, 21.4, 23.2: a world's name and a player's name are data. The
// result keeps them in their own fields, and Foreman's summaries, outcomes
// and preview steps name the world by its id and the player not at all.
func TestMCPProseHoldsNoWorldOrPlayerName(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeAdmin, image21)
	id := g.newWorld(inertWorld, "2.1.24-no-space-age.zip", false)

	res, out := call(t, cs, "list_worlds", map[string]any{})
	wantNoInert(t, "list_worlds", res)
	if !strings.Contains(asJSON(out), `"name":"`+inertWorld+`"`) || !strings.Contains(resultText(res), id) {
		t.Errorf("list_worlds lost the name field or the id: %s %s", resultText(res), asJSON(out))
	}
	res, out = call(t, cs, "start_server", map[string]any{"world_id": id})
	if res.IsError {
		t.Fatalf("start: %s", resultText(res))
	}
	wantNoInert(t, "start_server", res, out["outcome"])
	res, out = call(t, cs, "server_status", map[string]any{"world_id": id})
	wantNoInert(t, "server_status", res, out["last_result"])
	res, _ = call(t, cs, "list_snapshots", map[string]any{"world_id": id})
	wantNoInert(t, "list_snapshots", res)

	g.join(id, inertPlayer)
	res, _ = call(t, cs, "list_players", map[string]any{"world_id": id})
	wantNoInert(t, "list_players", res)
	res, _ = call(t, cs, "player_action", map[string]any{"world_id": id, "action": "promote", "name": inertPlayer})
	if res.IsError {
		t.Fatalf("player_action: %s", resultText(res))
	}
	wantNoInert(t, "player_action", res)
	res, out = call(t, cs, "kick_player", map[string]any{"world_id": id, "name": inertPlayer})
	wantNoInert(t, "kick_player preview", res, out["will"])
	res, out = call(t, cs, "force_stop", map[string]any{"world_id": id})
	wantNoInert(t, "force_stop preview", res, out["will"])

	// A player action the game did not answer is worded by Foreman too.
	g.fake.SetRCONRefuse(game.ContainerName(id), true)
	if err := g.fake.DropRCON(game.ContainerName(id)); err != nil {
		t.Fatal(err)
	}
	res, _ = call(t, cs, "player_action", map[string]any{"world_id": id, "action": "demote", "name": inertPlayer})
	if !res.IsError || !strings.Contains(resultText(res), "RCON") || !strings.Contains(resultText(res), "world "+id) {
		t.Errorf("player_action without RCON: %s", resultText(res))
	}
	wantNoInert(t, "player_action without RCON", res)
}

// SPEC 14.12, 7.13: a world that is busy with a switch refuses a mod change
// and a mod settings change in words that name both worlds by id.
func TestMCPBusyRefusalNamesWorldsByID(t *testing.T) {
	g, cs := modsMCP(t, true)
	fakeDefs(t, fmtestSettingDefs(t), nil)
	a := g.world20(inertWorld, "alpha_1.0.0")
	b := g.world20(inertWorld+" Two", "alpha_1.0.0", "fmtest_1.0.0")
	g.writeSettingsFile(b, gameFile(t, "2.0.77"))
	// A player online makes the switch wait out its countdown, which holds
	// it open until the test cancels it.
	g.startGame(a)
	g.join(a, "bob")
	g.wantSwitchRedirect(g.post(switchPath(b), url.Values{"from": {a}, "running": {"1"}, "countdown": {"600"}}))
	g.waitPage("Cancel stop")
	t.Cleanup(func() { _ = g.ctrl.CancelStop(context.Background(), a, game.Actor{Username: "alice"}) })

	want := "Switching from world " + a + " to world " + b + "."
	res, out := call(t, cs, "change_mods", map[string]any{"world_id": b, "kind": "disable", "names": []string{"alpha"}})
	if !res.IsError || !strings.Contains(resultText(res), want) {
		t.Errorf("change_mods while busy: %s %s", resultText(res), asJSON(out))
	}
	wantNoInert(t, "change_mods while busy", res)
	res, _ = call(t, cs, "change_mod_settings", map[string]any{"world_id": b, "values": map[string]any{"fm-sta-int": "5"}})
	if !res.IsError || !strings.Contains(resultText(res), want) {
		t.Errorf("change_mod_settings while busy: %s", resultText(res))
	}
	wantNoInert(t, "change_mod_settings while busy", res)
	res, _ = call(t, cs, "delete_world", map[string]any{"world_id": b})
	if !res.IsError || !strings.Contains(resultText(res), want) {
		t.Errorf("delete_world while busy: %s", resultText(res))
	}
	wantNoInert(t, "delete_world while busy", res)
	// The browser's pages keep the names (SPEC 7.13).
	g.wantContains("mods page", g.get(worldPath(b)), "Switching from "+inertWorld+" to "+inertWorld+" Two.")
}

// SPEC 14.12, 6.12: the delete preview's rollback warning names the world
// by its id.
func TestBulkWillNamesTheWorldByID(t *testing.T) {
	snap := world.Snapshot{Name: "20261102T120000Z", Manifest: world.Manifest{Label: "Before update", Reason: world.ReasonSwitch,
		TakenAt: time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)}}
	p := SnapshotBulkDeletePage{Frees: 4096, Items: []DeleteItem{{WorldID: "stopped", WorldName: inertWorld, Snapshot: snap, Rollback: "2.0.77"}}}
	will := bulkWill(p)
	if text := asJSON(will); strings.Contains(text, inertWorld) || !strings.Contains(text, "roll world stopped back") {
		t.Errorf("rollback warning: %s", text)
	}
}

// SPEC 14.12, 21.8: a mod change's preview steps name the world by its id.
func TestMCPModPlanStepsHoldNoWorldName(t *testing.T) {
	g, cs := modsMCP(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20(inertWorld)
	res, out := call(t, cs, "change_mods", map[string]any{"world_id": id, "kind": "install", "names": []string{"alpha"}})
	if res.IsError || len(strs(out["will"])) == 0 {
		t.Fatalf("preview: %s %s", resultText(res), asJSON(out))
	}
	wantNoInert(t, "change_mods preview", res, out["will"])
	if !strings.Contains(asJSON(out["will"]), id) {
		t.Errorf("the steps do not name the world by its id: %s", asJSON(out["will"]))
	}
}

// worldFields names the result fields under schema that hold a world's
// name or id: any property whose name holds "world".
func worldFields(schema any, path string) []string {
	var out []string
	m, ok := schema.(map[string]any)
	if !ok {
		return nil
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for k, v := range props {
			if strings.Contains(k, "world") {
				out = append(out, path+k)
			}
			out = append(out, worldFields(v, path+k+".")...)
		}
	}
	for _, k := range []string{"items", "additionalProperties"} {
		out = append(out, worldFields(m[k], path)...)
	}
	return out
}

// SPEC 14.12, 21.4: every tool whose result holds a world's name or id
// says that both are data, since an id is made from the name. The mods rig
// has a portal, so its admin token is listed every tool.
func TestMCPWorldToolsSayNamesAreData(t *testing.T) {
	_, cs := modsMCP(t, true)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, tool := range list.Tools {
		fields := worldFields(tool.OutputSchema, "")
		if tool.Name == "rename_world" {
			// Its result is the world's id and new name.
			fields = append(fields, "id", "name")
		}
		if len(fields) == 0 {
			continue
		}
		seen++
		if !strings.Contains(tool.Description, worldNameNote) {
			t.Errorf("%s returns %v but its description does not say world names and ids are data", tool.Name, fields)
		}
	}
	if seen < 20 {
		t.Errorf("only %d tools return a world; the schema walk is broken", seen)
	}
}
