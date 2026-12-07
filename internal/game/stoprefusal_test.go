package game

import (
	"context"
	"errors"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/docker/dockertest"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// SPEC 7.13, ADR 0039: a restart, a restore and a rollback ask whether
// their stop would refuse before they write their audit entry and begin,
// as an update and a mod change do. A game paused in Docker refuses the
// stop, so each is refused up front: a refusal, counted as refused, with
// no audit entry for the action itself and no operation begun. A restart
// records restart-refused; a restore and a rollback have no refused entry
// in the audit log (SPEC 12.9), so they record nothing, as their other
// refusals before the stop do.
func TestStopRefusalRefusesUpFront(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		op      telemetry.Op
		refused string // the audit entry, or "" for none
		prepare func(r *rig) (id string, act func() error)
	}{
		{"restart", telemetry.OpRestart, AuditRestartRefused, func(r *rig) (string, func() error) {
			id := r.newWorld("Paused restart")
			return id, func() error { return r.c.Restart(ctx, id, admin, StopOptions{}, StartOptions{}) }
		}},
		{"restore", telemetry.OpRestore, "", func(r *rig) (string, func() error) {
			id := r.newWorld("Paused restore")
			snap, err := r.worlds.TakeSnapshot(id, "kept", admin.Username)
			if err != nil {
				r.t.Fatal(err)
			}
			return id, func() error {
				_, err := r.c.Restore(ctx, id, admin, snap.Name, StopOptions{})
				return err
			}
		}},
		{"rollback", telemetry.OpRollback, "", func(r *rig) (string, func() error) {
			id := r.versionWorld("Paused rollback", "2.0.77", "2.0.77-no-space-age.zip")
			r.game.SetImage(ImageRef("2.1.24"), true)
			if err := r.c.Update(ctx, id, "2.1.24", admin, StopOptions{}, StartOptions{}); err != nil {
				r.t.Fatal(err)
			}
			return id, func() error {
				_, err := r.c.Rollback(ctx, id, admin, StopOptions{})
				return err
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id, act := tc.prepare(r)
			r.game.Daemon().Seed(dockertest.Container{Name: ContainerName(id), Status: "paused",
				Spec: docker.ContainerSpec{Labels: map[string]string{LabelWorld: id, LabelInstall: r.data}}})
			u := r.record(id, false)
			before := len(r.audit.list())
			opID := func() int64 {
				if op := r.c.Status(id).Operation; op != nil {
					return int64(op.ID)
				}
				return 0
			}
			last := opID()
			refused, failed := opsOf(tc.op, telemetry.ResultRefused), opsOf(tc.op, telemetry.ResultFailed)
			err := act()
			if !errors.Is(err, ErrPaused) || !IsRefusal(err) {
				t.Fatalf("%s = %v (refusal %t), want ErrPaused as a refusal", tc.name, err, IsRefusal(err))
			}
			var want []string
			if tc.refused != "" {
				want = []string{tc.refused}
			}
			var got []string
			for _, e := range r.audit.list()[before:] {
				got = append(got, e.Action)
			}
			if !equalStrings(got, want) {
				t.Errorf("audit entries %v, want %v", got, want)
			}
			if d := opsOf(tc.op, telemetry.ResultRefused) - refused; d != 1 {
				t.Errorf("refused %s operations rose by %v, want 1", tc.op, d)
			}
			if d := opsOf(tc.op, telemetry.ResultFailed) - failed; d != 0 {
				t.Errorf("failed %s operations rose by %v, want 0", tc.op, d)
			}
			if opID() != last {
				t.Errorf("an operation began: %+v", r.c.Status(id).Operation)
			}
			u.check(tc.name + " of a paused game")
		})
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
