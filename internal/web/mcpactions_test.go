package web

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// auditByToken returns the audit entries of one action made through the
// token named Claude.
func (g *gameRig) auditByToken(action string) []store.AuditEntry {
	var out []store.AuditEntry
	for _, e := range g.audit() {
		if e.Action == action && e.TokenName == "Claude" {
			out = append(out, e)
		}
	}
	return out
}

// SPEC 21.5, 12.9: start and stop run the Server page's code, wait for the
// action, say how it ended, and are audited under the token's owner and
// name. The Server page shows the result too.
func TestMCPStartAndStop(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)

	res, out := call(t, cs, "start_server", map[string]any{"world_id": id})
	if res.IsError || out["finished"] != true || !strings.Contains(asJSON(out), `"ok":true`) || resultText(res) != "World base is running." {
		t.Fatalf("start: %s %s", resultText(res), asJSON(out))
	}
	if g.ctrl.Status(id).State != game.StateRunning {
		t.Errorf("state after start: %s", g.ctrl.Status(id).State)
	}
	if got := g.auditByToken(game.AuditStart); len(got) != 1 || got[0].Username != "alice" {
		t.Errorf("start audit: %+v", got)
	}

	res, _ = call(t, cs, "stop_server", map[string]any{"world_id": id, "countdown_seconds": 601})
	if !res.IsError || !strings.Contains(resultText(res), "0 to 600") {
		t.Errorf("a countdown over 10 minutes: %s", resultText(res))
	}
	res, out = call(t, cs, "stop_server", map[string]any{"world_id": id, "countdown_seconds": 0})
	if res.IsError || out["finished"] != true || resultText(res) != "World base is stopped." {
		t.Fatalf("stop: %s %s", resultText(res), asJSON(out))
	}
	if g.ctrl.Status(id).State != game.StateStopped || len(g.auditByToken(game.AuditStop)) != 1 {
		t.Errorf("after stop: %s, audits %+v", g.ctrl.Status(id).State, g.audit())
	}
}

// SPEC 7.3: start and restart act only on the active world.
func TestMCPStartNeedsActiveWorld(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21, image20)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	old := g.oldWorld("Old")
	for _, tool := range []string{"start_server", "restart_server"} {
		res, _ := call(t, cs, tool, map[string]any{"world_id": old})
		if !res.IsError || !strings.Contains(resultText(res), "Only the active world can be started.") || !strings.Contains(resultText(res), "switch_world") {
			t.Errorf("%s on a world not active: %s", tool, resultText(res))
		}
	}
	res, _ := call(t, cs, "start_server", map[string]any{})
	if !res.IsError {
		t.Error("start without world_id was accepted")
	}
}

// SPEC 21.5: a call waits only so long; an action still running then is
// said to be running, carries on, and server_status reports its result.
func TestMCPActionStillRunning(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.startRunning()
	g.join(id, "bob") // the countdown warns only when someone is on
	was := mcpWait
	mcpWait = 50 * time.Millisecond
	t.Cleanup(func() { mcpWait = was })

	res, out := call(t, cs, "restart_server", map[string]any{"world_id": id, "countdown_seconds": 2})
	if res.IsError || out["finished"] != false || !strings.Contains(resultText(res), "still running") {
		t.Fatalf("restart: %s %s", resultText(res), asJSON(out))
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, st := call(t, cs, "server_status", map[string]any{"world_id": id})
		if last, ok := st["last_result"].(map[string]any); ok && last["action"] == game.AuditRestart {
			if last["ok"] != true {
				t.Errorf("restart result: %s", asJSON(st))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server_status never reported the restart: %s", asJSON(st))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.ContainsFunc(g.commands(id), func(c string) bool { return strings.Contains(c, "2 seconds") }) {
		t.Errorf("players were not warned: %q", g.commands(id))
	}
}

// SPEC 21.5, 6.3: a snapshot call returns the snapshot it took, audited
// with the token's name.
func TestMCPTakeSnapshot(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	res, out := call(t, cs, "take_snapshot", map[string]any{"world_id": id, "label": "Before the boss"})
	taken, _ := out["snapshots_taken"].([]any)
	if res.IsError || out["finished"] != true || len(taken) != 1 || !strings.Contains(asJSON(taken), `"untrusted_label":"Before the boss"`) ||
		resultText(res) != "Foreman took a snapshot of world base; its label is in untrusted_label." {
		t.Fatalf("snapshot: %s %s", resultText(res), asJSON(out))
	}
	list, err := g.worlds.Snapshots(id)
	if err != nil || len(list) != 1 || list[0].TakenBy != "alice" {
		t.Errorf("snapshots: %+v %v", list, err)
	}
}

// SPEC 21.5, 7.9: switch_world makes another world active, says which
// snapshot it took, and leaves a stopped game stopped unless asked.
func TestMCPSwitchWorld(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21, image20)
	base := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	old := g.oldWorld("Old")
	res, out := call(t, cs, "switch_world", map[string]any{"world_id": old})
	if res.IsError || out["finished"] != true || !strings.Contains(asJSON(out), `"ok":true`) ||
		!strings.HasPrefix(resultText(res), "The worlds are switched, from world base to world old.") || strings.Contains(resultText(res), "snapshots were taken") {
		t.Fatalf("switch: %s %s", resultText(res), asJSON(out))
	}
	// The world switched from words the same result with the target's id.
	_, st := call(t, cs, "server_status", map[string]any{"world_id": base})
	if !strings.Contains(asJSON(st), "from world base to world old") {
		t.Errorf("status of the old world: %s", asJSON(st))
	}
	sum, err := g.worlds.Get(context.Background(), old)
	if err != nil || !sum.Active {
		t.Errorf("Old is not active: %+v %v", sum, err)
	}
	if g.ctrl.Status(old).State != game.StateStopped {
		t.Errorf("the switch started the game: %s", g.ctrl.Status(old).State)
	}
	if len(g.auditByToken(game.AuditSwitch)) != 1 {
		t.Errorf("switch audit: %+v", g.audit())
	}
	if taken, _ := out["snapshots_taken"].([]any); len(taken) == 0 || !strings.Contains(asJSON(taken), `"reason":"switch"`) {
		t.Errorf("the switch's snapshot was not reported: %s", asJSON(out))
	}
}

// SPEC 21.6, 8.5: chat goes out with the token's name in brackets in front,
// is audited, and follows the Chat page's rules with the prefix counted.
func TestMCPChat(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.startRunning()

	res, out := call(t, cs, "send_chat", map[string]any{"world_id": id, "message": "Restarting in 5 minutes"})
	if res.IsError || out["sent"] != "[Claude] Restarting in 5 minutes" {
		t.Fatalf("chat: %s %s", resultText(res), asJSON(out))
	}
	if !slices.Contains(g.commands(id), "[Claude] Restarting in 5 minutes") {
		t.Errorf("the game was sent %q", g.commands(id))
	}
	if got := g.auditByToken(game.AuditChat); len(got) != 1 || got[0].Detail != "[Claude] Restarting in 5 minutes" {
		t.Errorf("chat audit: %+v", got)
	}

	for name, msg := range map[string]string{
		"command":        "/c game.print(1)",
		"empty":          "   ",
		"too long whole": strings.Repeat("x", game.MaxChatRunes-len("[Claude] ")+1),
	} {
		res, _ := call(t, cs, "send_chat", map[string]any{"world_id": id, "message": msg})
		if !res.IsError {
			t.Errorf("%s was sent", name)
		}
	}
	if res, _ := call(t, cs, "send_chat", map[string]any{"world_id": id, "message": strings.Repeat("x", game.MaxChatRunes-len("[Claude] "))}); res.IsError {
		t.Errorf("a line at the limit was refused: %s", resultText(res))
	}
}

// SPEC 21.5, 7.4: a switch that would have to start past the pre-start
// check's problems is refused, with the problems in untrusted_problems.
func TestMCPSwitchRefusesStartWithProblems(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21, image20)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	id, err := g.worlds.Create(context.Background(), "Newer", "2.0.77", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "savefile", "testdata", "2.1.24-no-space-age.zip")) //nolint:gosec // a fixed test fixture
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.worlds.Dirs().Worlds, id, world.SavesDir, "base.zip"), b, 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}
	res, out := call(t, cs, "switch_world", map[string]any{"world_id": id, "start": true})
	problems, _ := out["untrusted_problems"].([]any)
	if !res.IsError || len(problems) < 2 || !strings.Contains(resultText(res), "untrusted_problems") {
		t.Fatalf("switch: %s %s", resultText(res), asJSON(out))
	}
	if sum, _ := g.worlds.Get(context.Background(), id); sum.Active {
		t.Error("the refused switch made the world active")
	}
	// A refusal is audited, with the token's name (SPEC 7.13, 12.9).
	if got := g.auditByToken(game.AuditSwitchRefused); len(got) != 1 || got[0].WorldID != "base" || !strings.Contains(got[0].Detail, "from base to "+id) {
		t.Errorf("switch-refused audit: %+v (all: %+v)", got, g.audit())
	}
	if len(g.auditByToken(game.AuditSwitch)) != 0 {
		t.Errorf("a refused switch was audited as a switch: %+v", g.audit())
	}
	// The same refusal over REST is audited the same way (SPEC 23.2).
	apiOnFor(t, g.harness)
	u, _, _ := g.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeOperate)
	if rec := apiReq(g.harness, "POST", toolPath("switch_world"), `{"world_id":"`+id+`","start":true}`, bearer(secret)); rec.Code != 422 {
		t.Errorf("REST switch: %d %q", rec.Code, rec.Body)
	}
	var rest []store.AuditEntry
	for _, e := range g.audit() {
		if e.Action == game.AuditSwitchRefused && e.TokenName == "Script" {
			rest = append(rest, e)
		}
	}
	if len(rest) != 1 {
		t.Errorf("REST switch-refused audit: %+v", g.audit())
	}
	if g.ctrl.Status("base").State != game.StateStopped {
		t.Errorf("a refused switch changed the game: %s", g.ctrl.Status("base").State)
	}
}

// SPEC 7.6, 21.5: a stop with no countdown given warns players for the
// app's default.
func TestMCPStopDefaultCountdown(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.startRunning()
	g.join(id, "bob")
	was := mcpWait
	mcpWait = 50 * time.Millisecond
	t.Cleanup(func() { mcpWait = was })
	asked := time.Now()
	if res, out := call(t, cs, "stop_server", map[string]any{"world_id": id}); res.IsError || out["finished"] != false {
		t.Fatalf("stop: %s %s", resultText(res), asJSON(out))
	}
	var ends time.Time
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if op := g.ctrl.Status(id).Operation; op != nil {
			if e, ok := op.CountdownEnds(); ok {
				ends = e
				break
			}
		}
	}
	if d := ends.Sub(asked); d < game.StopCountdown-5*time.Second || d > game.StopCountdown+5*time.Second {
		t.Errorf("countdown ends %v after the call, want about %v", d, game.StopCountdown)
	}
	if err := g.ctrl.CancelStop(context.Background(), id, game.Actor{Username: "alice"}); err != nil {
		t.Fatal(err)
	}
}

// SPEC 7.6, 21.5: cancel_stop cancels a stop countdown as the Server
// page's Cancel stop does, audited with the token's name.
func TestMCPCancelStop(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.startRunning()
	g.join(id, "bob")
	was := mcpWait
	mcpWait = 50 * time.Millisecond
	t.Cleanup(func() { mcpWait = was })
	if res, out := call(t, cs, "stop_server", map[string]any{"world_id": id, "countdown_seconds": 60}); res.IsError || out["finished"] != false {
		t.Fatalf("stop: %s %s", resultText(res), asJSON(out))
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if op := g.ctrl.Status(id).Operation; op != nil {
			if _, ok := op.CountdownEnds(); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the countdown never began")
		}
	}
	res, out := call(t, cs, "cancel_stop", map[string]any{"world_id": id})
	if res.IsError || out["finished"] != true {
		t.Fatalf("cancel_stop: %s %s", resultText(res), asJSON(out))
	}
	if got := g.auditByToken(game.AuditStopCancel); len(got) != 1 || got[0].Username != "alice" {
		t.Errorf("stop-cancel audit: %+v", got)
	}
	for deadline := time.Now().Add(10 * time.Second); !g.ctrl.Status(id).Operation.Done; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the stop never ended")
		}
	}
	if st := g.ctrl.Status(id).State; st != game.StateRunning {
		t.Errorf("state after the cancel: %s", st)
	}
	// As on the Server page, a cancel that finds no countdown is no error.
	res, out = call(t, cs, "cancel_stop", map[string]any{"world_id": id})
	if res.IsError || out["finished"] != false || out["nothing_to_do"] != true || !strings.Contains(resultText(res), "no stop countdown") {
		t.Errorf("a cancel with no countdown: %s", resultText(res))
	}
}

// SPEC 21.5: the action goes on when the client leaves, and server_status
// reports how it ended.
func TestMCPActionOutlivesTheClient(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeOperate, image21)
	id := g.startRunning()
	g.join(id, "bob")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := callTool(t, ctx, cs, "stop_server", map[string]any{"world_id": id, "countdown_seconds": 2}); err == nil {
		t.Fatal("the call outlived its context")
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		_, st := call(t, cs, "server_status", map[string]any{"world_id": id})
		if last, ok := st["last_result"].(map[string]any); ok && last["action"] == game.AuditStop {
			if last["ok"] != true || st["state"] != string(game.StateStopped) {
				t.Errorf("stop result: %s", asJSON(st))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server_status never reported the stop: %s", asJSON(st))
		}
	}
}
