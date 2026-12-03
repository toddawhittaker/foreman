package web

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/auth"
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
