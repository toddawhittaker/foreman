package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

// SPEC 23.5: a fault Foreman cannot word answers 500 with general wording,
// even when a real tool met it, and the reason goes only to the log.
func TestAPIToolFaultAnswers500(t *testing.T) {
	hn := newHarness(t, nil)
	apiOnFor(t, hn)
	u, _, _ := hn.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, hn, u, "Script", auth.ScopeRead)
	dir := hn.worlds.Dirs().Worlds
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // a folder needs its search bit
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("the worlds folder is readable without permission (running as root)")
	}
	rec := apiReq(hn, http.MethodPost, toolPath("list_worlds"), "", bearer(secret))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("list_worlds over an unreadable folder: %d %q, want 500", rec.Code, rec.Body)
	}
	a := decodeAnswer(t, rec)
	if !strings.HasPrefix(a.Error, mcpFaultText) || strings.Contains(rec.Body.String(), dir) || a.Result != nil {
		t.Errorf("the answer is not in general terms: %q", rec.Body)
	}
	if !strings.Contains(hn.logs.String(), "list the worlds") {
		t.Errorf("the reason is not in the log: %q", hn.logs.String())
	}
}

// SPEC 23.5: an action the controller refuses, such as starting a game
// already running, answers 422 with the tool's error and its result, not
// 200; an action that works still answers 200.
func TestAPIRefusedActionAnswers422(t *testing.T) {
	g := newGameRig(t, image21)
	apiOnFor(t, g.harness)
	u, _, _ := g.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeOperate)
	id := g.startRunning()
	rec := apiReq(g.harness, http.MethodPost, toolPath("start_server"), `{"world_id":"`+id+`"}`, bearer(secret))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("start a running game: %d %q, want 422", rec.Code, rec.Body)
	}
	a := decodeAnswer(t, rec)
	outcome, _ := a.Result["outcome"].(map[string]any)
	if a.Error == "" || a.Message != "" || outcome == nil || outcome["ok"] != false {
		t.Errorf("the refusal lacks its error or result: %q", rec.Body)
	}
	rec = apiReq(g.harness, http.MethodPost, toolPath("stop_server"), `{"world_id":"`+id+`","countdown_seconds":0}`, bearer(secret))
	if rec.Code != http.StatusOK {
		t.Errorf("stop: %d %q, want 200", rec.Code, rec.Body)
	}
}

// SPEC 23.5: only mcpFail's own wording is a fault. A refusal Foreman words
// itself, even one that starts "Foreman could not", is a 422.
func TestFaultTextIsOnlyMCPFail(t *testing.T) {
	if !isFaultText(mcpFault("list the worlds").Error()) {
		t.Error("mcpFail's wording is not a fault")
	}
	for _, refusal := range []string{
		inEnglish(i18n.M("server.console.unreachable")),
		"the game versions could not be listed because Docker Hub could not be reached; try again later",
	} {
		if isFaultText(refusal) {
			t.Errorf("%q counts as a fault", refusal)
		}
	}
}

// SPEC 23.5: a console command the game did not take over RCON is a
// refusal, 422, though its words start "Foreman could not".
func TestAPIConsoleWithoutRCONAnswers422(t *testing.T) {
	g := newGameRig(t, image21)
	apiOnFor(t, g.harness)
	u, _, _ := g.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeAdmin)
	id := g.startRunning()
	body := `{"world_id":"` + id + `","command":"/time"}`
	rec := apiReq(g.harness, http.MethodPost, toolPath("run_console_command"), body, bearer(secret))
	code, _ := decodeAnswer(t, rec).Result[confirmCodeKey].(string)
	if rec.Code != http.StatusOK || code == "" {
		t.Fatalf("preview: %d %q", rec.Code, rec.Body)
	}
	g.fake.SetRCONRefuse(game.ContainerName(id), true)
	if err := g.fake.DropRCON(game.ContainerName(id)); err != nil {
		t.Fatal(err)
	}
	rec = apiReq(g.harness, http.MethodPost, toolPath("run_console_command"),
		`{"world_id":"`+id+`","command":"/time","confirm_code":"`+code+`"}`, bearer(secret))
	if a := decodeAnswer(t, rec); rec.Code != http.StatusUnprocessableEntity || !strings.HasPrefix(a.Error, "Foreman could not reach the game over RCON") {
		t.Errorf("console without RCON: %d %q, want 422", rec.Code, rec.Body)
	}
}

// SPEC 23.5: Docker Hub out of reach is a refusal, 422, not Foreman's fault.
func TestAPIDockerHubDownAnswers422(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{versionsErr: errors.New("no route to host"), latestErr: errors.New("no route to host")})
	apiOnFor(t, g.harness)
	u, _, _ := g.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeAdmin)
	rec := apiReq(g.harness, http.MethodPost, toolPath("list_game_versions"), `{}`, bearer(secret))
	if a := decodeAnswer(t, rec); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(a.Error, "Docker Hub could not be reached") {
		t.Errorf("Docker Hub down: %d %q, want 422", rec.Code, rec.Body)
	}
}

// SPEC 23.5, 7.6: a stop cancelled while the call waits is refused with
// 422 (only 200, 422 and 500 answer a tool), in words that say it was
// called off rather than that it failed.
func TestAPICancelledStopSaysCalledOff(t *testing.T) {
	g := newGameRig(t, image21)
	apiOnFor(t, g.harness)
	u, _, _ := g.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeOperate)
	id := g.startRunning()
	g.join(id, "bob")
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if op := g.ctrl.Status(id).Operation; op != nil {
				if _, ok := op.CountdownEnds(); ok {
					_ = g.ctrl.CancelStop(context.Background(), id, game.Actor{Username: "alice"})
					return
				}
			}
		}
	}()
	rec := apiReq(g.harness, http.MethodPost, toolPath("stop_server"), `{"world_id":"`+id+`","countdown_seconds":60}`, bearer(secret))
	a := decodeAnswer(t, rec)
	if rec.Code != http.StatusUnprocessableEntity || a.Error != "The stop on world "+id+" was called off, so the game runs on; see outcome." {
		t.Errorf("cancelled stop: %d %q", rec.Code, rec.Body)
	}
}
