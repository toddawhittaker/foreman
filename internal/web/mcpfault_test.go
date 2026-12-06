package web

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// SPEC 24.6: a restore, rollback or update whose operation ends in a fault
// Foreman cannot word counts as an error, though the tool answers with the
// action's outcome rather than through mcpFail; a refused action counts as
// refused, as the REST API's 422 says, and one that worked as ok.
func TestToolCallActionFaultCountsAsError(t *testing.T) {
	hn := newHarness(t, nil)
	s := hn.srv()
	id := metricsWorld(t, hn, "Base", 10)
	sum, err := s.worlds.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var end error
	srv := mcp.NewServer(&mcp.Implementation{Name: "foreman", Version: "test"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "zq7_restore"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, mcpActionOut, error) {
		return s.mcpRun(ctx, req, sum, game.AuditRestore, []string{id}, true, func(context.Context) actionResult {
			return s.finish(id, game.AuditRestore, end)
		})
	})
	srv.AddReceivingMiddleware(countToolCalls(auth.ScopeAdmin, map[string]bool{"zq7_restore": true}))
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	count := func(r telemetry.APIResult) float64 {
		return telemetry.Read("foreman_api_calls_total", map[string]string{"tool": "zq7_restore", "scope": auth.ScopeAdmin, "result": string(r)})
	}
	for _, tc := range []struct {
		name string
		end  error
		want telemetry.APIResult
	}{
		{"fault", fmt.Errorf("write the save: %w", errors.New("disk on fire")), telemetry.APIError},
		{"refusal", game.ErrAlreadyRunning, telemetry.APIRefused},
		{"done", nil, telemetry.APIOK},
	} {
		end = tc.end
		before := map[telemetry.APIResult]float64{}
		for _, r := range []telemetry.APIResult{telemetry.APIOK, telemetry.APIRefused, telemetry.APIError} {
			before[r] = count(r)
		}
		res, out := call(t, cs, "zq7_restore", map[string]any{})
		if res.IsError || out["finished"] != true {
			t.Fatalf("%s: the action did not finish: %s %s", tc.name, resultText(res), asJSON(out))
		}
		for _, r := range []telemetry.APIResult{telemetry.APIOK, telemetry.APIRefused, telemetry.APIError} {
			want := 0.0
			if r == tc.want {
				want = 1
			}
			if got := count(r) - before[r]; got != want {
				t.Errorf("%s: counted %v times as %s, want %v", tc.name, got, r, want)
			}
		}
	}
}

// SPEC 21.4, 21.5: server_status shows detached work, such as a clone, for
// as long as it runs, past the call's wait, and not once it has ended.
func TestMCPStatusShowsDetachedWorkUntilItEnds(t *testing.T) {
	hn := newHarness(t, nil)
	u := mcpOn(t, hn)
	secret, _ := apiToken(t, hn, u, "Claude", auth.ScopeRead)
	id := metricsWorld(t, hn, "Base", 10)
	s := hn.srv()
	was := mcpWait
	mcpWait = 10 * time.Millisecond
	t.Cleanup(func() { mcpWait = was })
	release := make(chan struct{})
	if done, err := s.mcpDetached(context.Background(), AuditClone, []string{id}, func(context.Context) error {
		<-release
		return nil
	}); done || err != nil {
		t.Fatalf("slow work: %v %v", done, err)
	}
	// Well past the call's wait, the clone still runs and still shows.
	time.Sleep(20 * mcpWait)
	out, isErr := mcpCall(t, hn, secret, "server_status", map[string]any{"world_id": id})
	running, _ := out["running_action"].(map[string]any)
	if isErr || running == nil || running["action"] != AuditClone {
		t.Errorf("while the clone runs: %s", asJSON(out))
	}
	close(release)
	for deadline := time.Now().Add(10 * time.Second); len(s.runs.detachedOn(id)) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the clone never ended")
		}
	}
	out, isErr = mcpCall(t, hn, secret, "server_status", map[string]any{"world_id": id})
	if _, ok := out["running_action"]; isErr || ok {
		t.Errorf("after the clone ended: %s", asJSON(out))
	}
}
