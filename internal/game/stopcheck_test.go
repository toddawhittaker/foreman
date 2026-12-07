package game

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// liveSidecarDown starts a world at 2.0.77 on a live sidecar rig, with the
// game running, then removes the sidecar, so a start after a stop would find
// no network while the stop itself would go ahead.
func liveSidecarDown(t *testing.T, prepare func(r *rig, id string)) (*rig, string) {
	t.Helper()
	r, _, _ := liveSidecarRig(t, false, true)
	id := r.versionWorld("Sidecar down", "2.0.77", "2.0.77-no-space-age.zip")
	r.stop = r.run(r.c)
	if prepare != nil {
		prepare(r, id)
	}
	r.start(id)
	removeSidecar(t, r, "tailscale")
	if _, err := r.c.gameNetwork(context.Background()); !errors.Is(err, ErrNetwork) {
		t.Fatalf("gameNetwork = %v, want the network refused", err)
	}
	return r, id
}

// SPEC 10.3, 12.9: an update of a running game checks the pre-start
// problems before the game network, so a game with both a mod problem and
// a down sidecar gets the problems, with "Start anyway", as before ADR 0039.
func TestUpdatePrecheckWinsOverTheNetwork(t *testing.T) {
	r, id := liveSidecarDown(t, func(r *rig, id string) { r.putModZip(id, "oldmod", "2.0") })
	before := len(r.audit.list())
	err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
	if _, ok := errors.AsType[*PrecheckError](err); !ok {
		t.Fatalf("Update = %v, want a *PrecheckError", err)
	}
	var got []string
	for _, e := range r.audit.list()[before:] {
		got = append(got, e.Action)
	}
	if want := []string{AuditUpdateRefused}; !slices.Equal(got, want) {
		t.Errorf("audit entries %v, want %v", got, want)
	}
	if v := r.metaVersion(id); v != "2.0.77" {
		t.Errorf("world at %s", v)
	}
}

// SPEC 12.9, ADR 0039: a fault in the check before a restore or a rollback,
// such as the network the start after it needs, is not a refusal. With no
// refused entry, the action is audited as itself and counted as failed.
func TestStopCheckFaultIsAuditedForRestoreAndRollback(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		op     telemetry.Op
		action string
		act    func(r *rig, id string) error
	}{
		{"restore", telemetry.OpRestore, AuditRestore, func(r *rig, id string) error {
			snap, err := r.worlds.TakeSnapshot(id, "kept", admin.Username)
			if err != nil {
				r.t.Fatal(err)
			}
			_, err = r.c.Restore(ctx, id, admin, snap.Name, StopOptions{})
			return err
		}},
		{"rollback", telemetry.OpRollback, AuditRollback, func(r *rig, id string) error {
			_, err := r.c.Rollback(ctx, id, admin, StopOptions{})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, id := liveSidecarDown(t, func(r *rig, id string) {
				if tc.action != AuditRollback {
					return
				}
				r.game.SetImage(ImageRef("2.1.24"), true)
				if err := r.c.Update(ctx, id, "2.1.24", admin, StopOptions{}, StartOptions{}); err != nil {
					t.Fatal(err)
				}
			})
			before := len(r.audit.list())
			failed := opsOf(tc.op, telemetry.ResultFailed)
			err := tc.act(r, id)
			if !errors.Is(err, ErrNetwork) || IsRefusal(err) {
				t.Fatalf("%s = %v (refusal %t), want the network fault", tc.name, err, IsRefusal(err))
			}
			var got []string
			for _, e := range r.audit.list()[before:] {
				got = append(got, e.Action)
			}
			if want := []string{tc.action}; !slices.Equal(got, want) {
				t.Errorf("audit entries %v, want %v", got, want)
			}
			if d := opsOf(tc.op, telemetry.ResultFailed) - failed; d != 1 {
				t.Errorf("failed %s operations rose by %v, want 1", tc.op, d)
			}
		})
	}
}

// SPEC 24.6: a panic before the operation begins unwinds with a nil error;
// it is not counted as an operation that succeeded.
func TestPreOpCountsNoPanicAsDone(t *testing.T) {
	ok := opsOf(telemetry.OpRestart, telemetry.ResultOK)
	func() {
		defer func() { _ = recover() }()
		var err error
		pre := preOp{action: AuditRestart}
		defer pre.count(&err)
		panic("before the operation began")
	}()
	if d := opsOf(telemetry.OpRestart, telemetry.ResultOK) - ok; d != 0 {
		t.Errorf("ok restart operations rose by %v, want 0", d)
	}
}
