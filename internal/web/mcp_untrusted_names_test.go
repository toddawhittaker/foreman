package web

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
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
