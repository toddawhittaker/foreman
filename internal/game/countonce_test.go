package game

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/docker/dockertest"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 7.13, 24.6: an action its checks end before its operation began is
// counted exactly once, with the result its audit entry and page show:
// refused for a check refusing it, failed for a fault. A start, a restart
// or a switch that starts its new world counts that start once too. These
// pin the checks that record an audit entry (refused and checkFailed),
// beside the ones TestEarlyRefusalsCountedOnce pins.
func TestChecksBeforeAnOperationCountOnce(t *testing.T) {
	ctx := context.Background()
	paused := func(r *rig, id string) {
		r.game.Daemon().Seed(dockertest.Container{Name: ContainerName(id), Status: "paused",
			Spec: docker.ContainerSpec{Labels: map[string]string{LabelWorld: id, LabelInstall: r.data}}})
	}
	type setup struct {
		starts string // the world whose start is counted, or ""
		act    func() error
	}
	cases := []struct {
		name   string
		op     telemetry.Op
		result telemetry.Result
		prep   func(r *rig) setup
	}{
		{"restart of an archived world", telemetry.OpRestart, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Archived restart")
			r.archiveInPlace(id)
			return setup{id, func() error { return r.c.Restart(ctx, id, admin, StopOptions{}, StartOptions{}) }}
		}},
		{"restart of a paused game", telemetry.OpRestart, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Paused restart")
			paused(r, id)
			return setup{id, func() error { return r.c.Restart(ctx, id, admin, StopOptions{}, StartOptions{}) }}
		}},
		{"update of a newer world", telemetry.OpUpdate, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Newer update")
			writeNewerMeta(r.t, filepath.Join(r.worldDir(id), world.MetaFile))
			return setup{"", func() error { return r.c.Update(ctx, id, "2.1.99", admin, StopOptions{}, StartOptions{}) }}
		}},
		{"update to an older version", telemetry.OpUpdate, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Older update")
			return setup{"", func() error { return r.c.Update(ctx, id, "1.1.0", admin, StopOptions{}, StartOptions{}) }}
		}},
		{"update of a paused game", telemetry.OpUpdate, telemetry.ResultRefused, func(r *rig) setup {
			id := r.versionWorld("Paused update", "2.0.77", "2.0.77-no-space-age.zip")
			paused(r, id)
			return setup{"", func() error { return r.c.Update(ctx, id, "2.1.24", admin, StopOptions{}, StartOptions{}) }}
		}},
		{"update with Docker failing", telemetry.OpUpdate, telemetry.ResultFailed, func(r *rig) setup {
			id := r.versionWorld("Docker update", "2.0.77", "2.0.77-no-space-age.zip")
			paused(r, id)
			return setup{"", func() error {
				r.game.Daemon().SetCallFailure("GET", "json", 500, "inspect on fire")
				defer r.game.Daemon().SetCallFailure("GET", "json", 0, "")
				return r.c.Update(ctx, id, "2.1.24", admin, StopOptions{}, StartOptions{})
			}}
		}},
		{"mod change of a newer world", telemetry.OpMods, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Newer mods")
			op := r.modOp(id, "nothing")
			writeNewerMeta(r.t, filepath.Join(r.worldDir(id), world.MetaFile))
			return setup{"", func() error { return r.applyMods(id, op) }}
		}},
		{"mod change of changed mods", telemetry.OpMods, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Changed mods")
			op := r.modOp(id, "nothing")
			op.Fingerprint = "stale"
			return setup{"", func() error { return r.applyMods(id, op) }}
		}},
		{"mod change of a paused game", telemetry.OpMods, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("Paused mods")
			paused(r, id)
			return setup{"", func() error { return r.applyMods(id, r.modOp(id, "nothing")) }}
		}},
		{"mod change with no fetcher", telemetry.OpMods, telemetry.ResultRefused, func(r *rig) setup {
			id := r.newWorld("No fetcher")
			op := r.modOp(id, "install flib", ModDownload{Mod: "flib"})
			return setup{"", func() error { return r.applyMods(id, op) }}
		}},
		{"switch to an archived world", telemetry.OpSwitch, telemetry.ResultRefused, func(r *rig) setup {
			a, b := r.twoWorlds()
			r.waitState(a, StateStopped)
			r.archiveInPlace(b)
			return setup{b, func() error { return r.c.Switch(ctx, a, b, admin, StopOptions{}, StartOptions{}, true) }}
		}},
		{"switch refused by its caller", telemetry.OpSwitch, telemetry.ResultRefused, func(r *rig) setup {
			a, b := r.twoWorlds()
			return setup{b, func() error {
				r.c.RefuseSwitch(ctx, a, b, admin, SwitchPlan{})
				return Refusal(ErrSwitchNoTarget)
			}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			s := tc.prep(r)
			results := []telemetry.Result{telemetry.ResultOK, telemetry.ResultRefused, telemetry.ResultFailed}
			ops, starts := map[telemetry.Result]float64{}, map[telemetry.Result]float64{}
			for _, res := range results {
				ops[res] = opsOf(tc.op, res)
				if s.starts != "" {
					starts[res] = startsOf(s.starts, res)
				}
			}
			if err := s.act(); err == nil {
				t.Fatal("the action ran, want it ended by its checks")
			}
			for _, res := range results {
				want := 0.0
				if res == tc.result {
					want = 1
				}
				if d := opsOf(tc.op, res) - ops[res]; d != want {
					t.Errorf("%s %s operations rose by %v, want %v", tc.op, res, d, want)
				}
				if s.starts == "" {
					continue
				}
				if d := startsOf(s.starts, res) - starts[res]; d != want {
					t.Errorf("%s starts rose by %v, want %v", res, d, want)
				}
			}
		})
	}
}
