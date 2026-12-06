package web

import (
	"context"
	"errors"
	"fmt"
	"testing"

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
