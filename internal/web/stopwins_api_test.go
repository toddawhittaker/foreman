package web

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 7.6, 21, 23: a stop asked over REST or MCP while a restart is in
// its start step wins, whatever start was asked: the stop goes ahead
// instead of being refused as busy, the restart says the stop ended it,
// and the game ends stopped. The page disables Stop during an operation,
// so only API and MCP callers reach this.
func TestStopOverAPIDuringARestartsStartWins(t *testing.T) {
	for _, via := range []string{"REST", "MCP"} {
		t.Run(via, func(t *testing.T) {
			// Each start loads for a while, so the stop lands while the
			// restart's game loads.
			fake := fakegame.New(t, fakegame.Config{Images: []string{image21}, LoadDelay: 2 * time.Second})
			g := newGameRigOn(t, fake.Host(), fake)
			apiOnFor(t, g.harness)
			u, _, _ := g.store.UserByUsername(context.Background(), "alice")
			secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeOperate)
			id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
			by := game.Actor{UserID: u.ID, Username: u.Username}
			if err := g.ctrl.Start(context.Background(), id, by, game.StartOptions{}); err != nil {
				t.Fatal(err)
			}
			restarted := make(chan error, 1)
			go func() {
				restarted <- g.ctrl.Restart(context.Background(), id, by, game.StopOptions{}, game.StartOptions{})
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				op := g.ctrl.Status(id).Operation
				if op != nil && op.Action == game.AuditRestart && !op.Done && loadStepRuns(op) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the restart never reached its load step: %+v", op)
				}
				time.Sleep(10 * time.Millisecond)
			}
			args := map[string]any{"world_id": id, "countdown_seconds": 0}
			switch via {
			case "REST":
				status, a := apiPost(t, g.harness, secret, "stop_server", args)
				if status != http.StatusOK || a.Result["finished"] != true {
					t.Fatalf("/api/ stop: %d %+v", status, a)
				}
				if o, _ := a.Result["outcome"].(map[string]any); o == nil || o["ok"] != true {
					t.Errorf("/api/ stop outcome %+v, want ok", a.Result["outcome"])
				}
			case "MCP":
				out, isErr := mcpCall(t, g.harness, secret, "stop_server", args)
				if isErr || out["finished"] != true {
					t.Fatalf("/mcp stop: %v", out)
				}
				if o, _ := out["outcome"].(map[string]any); o == nil || o["ok"] != true {
					t.Errorf("/mcp stop outcome %+v, want ok", out["outcome"])
				}
			}
			select {
			case err := <-restarted:
				if se, ok := errors.AsType[*game.StartError](err); !ok || se.Kind != game.StartStopAsked {
					t.Errorf("restart = %v, want it to say the stop ended it", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the restart did not end")
			}
			if st := g.ctrl.Status(id).State; st != game.StateStopped {
				t.Errorf("state %s after the stop, want stopped", st)
			}
		})
	}
}

// SPEC 7.6, 7.9, 21, 23: a stop asked over REST or MCP while a switch is
// in its start step wins when it names the old world, as it does when it
// names the new one: either world may be the one a caller takes to be
// active. The new world's game the switch was starting ends stopped.
func TestStopOverAPINamingTheOldWorldDuringASwitchsStartWins(t *testing.T) {
	for _, via := range []string{"REST", "MCP"} {
		t.Run(via, func(t *testing.T) {
			fake := fakegame.New(t, fakegame.Config{Images: []string{image21}, LoadDelay: 2 * time.Second})
			g := newGameRigOn(t, fake.Host(), fake)
			apiOnFor(t, g.harness)
			u, _, _ := g.store.UserByUsername(context.Background(), "alice")
			secret, _ := apiToken(t, g.harness, u, "Script", auth.ScopeOperate)
			from := g.newWorld("Alpha", "2.1.24-no-space-age.zip", false)
			to := g.newWorld("Beta", "2.1.24-no-space-age.zip", false)
			by := game.Actor{UserID: u.ID, Username: u.Username}
			if err := g.ctrl.Start(context.Background(), from, by, game.StartOptions{}); err != nil {
				t.Fatal(err)
			}
			switched := make(chan error, 1)
			go func() {
				switched <- g.ctrl.Switch(context.Background(), from, to, by, game.StopOptions{}, game.StartOptions{}, true)
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				op := g.ctrl.Status(to).Operation
				if op != nil && op.Action == game.AuditSwitch && !op.Done && loadStepRuns(op) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the switch never reached its load step: %+v", op)
				}
				time.Sleep(10 * time.Millisecond)
			}
			args := map[string]any{"world_id": from, "countdown_seconds": 0}
			var out map[string]any
			switch via {
			case "REST":
				status, a := apiPost(t, g.harness, secret, "stop_server", args)
				if status != http.StatusOK {
					t.Fatalf("/api/ stop: %d %+v", status, a)
				}
				out = a.Result
			case "MCP":
				res, isErr := mcpCall(t, g.harness, secret, "stop_server", args)
				if isErr {
					t.Fatalf("/mcp stop: %v", res)
				}
				out = res
			}
			if out["finished"] != true {
				t.Fatalf("stop naming the old world did not finish: %v", out)
			}
			if o, _ := out["outcome"].(map[string]any); o == nil || o["ok"] != true {
				t.Errorf("stop outcome %+v, want ok: it wins over the switch's start", out["outcome"])
			}
			select {
			case err := <-switched:
				if !game.StopEndedStart(err) {
					t.Errorf("switch = %v, want it to say the stop ended it", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the switch did not end")
			}
			for _, id := range []string{from, to} {
				if st := g.ctrl.Status(id).State; st != game.StateStopped {
					t.Errorf("state of %s %s after the stop, want stopped", id, st)
				}
			}
		})
	}
}

func loadStepRuns(op *game.Operation) bool {
	for _, s := range op.Steps {
		if s.Name == game.StepLoad {
			return s.State == game.StepProgress
		}
	}
	return false
}
