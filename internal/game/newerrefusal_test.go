package game

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.1, 9.4, 12.9: a mod change to a running world a newer Foreman
// wrote is refused before the stop, as an update is: the game keeps
// running, no save is asked for, no "Before mod change" snapshot is taken,
// and the change is audited as refused. A mod-settings upload takes the
// same path.
func TestNewerWorldModChangeIsRefusedBeforeTheStop(t *testing.T) {
	cases := []struct {
		name   string
		change world.ModChange
	}{
		{"turn a mod off", world.ModChange{Enabled: map[string]bool{"oldmod": false}}},
		{"mod-settings upload", world.ModChange{Settings: []byte("not a real settings file")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Newer")
			r.putModZip(id, "oldmod", "2.1")
			r.start(id)
			r.writeNewerFormat(id)
			snaps := len(r.snapshots(id))
			audits := len(r.audit.list())
			saves := countOf(r.commands(id), "/server-save")

			op := ModOp{Change: tc.change, Fingerprint: r.fingerprint(id), Summary: tc.name}
			err := r.applyMods(id, op)
			if !errors.Is(err, world.ErrNewerFormat) || !IsRefusal(err) {
				t.Fatalf("ApplyMods = %v (refusal %t), want ErrNewerFormat as a refusal", err, IsRefusal(err))
			}
			if st := r.c.Status(id); st.State != StateRunning {
				t.Errorf("game state %q after the refusal, want it still running", st.State)
			}
			if c := r.container(id); c.Status != "running" {
				t.Errorf("the game's container is %q, want it still running", c.Status)
			}
			if n := countOf(r.commands(id), "/server-save") - saves; n != 0 {
				t.Errorf("%d saves asked for, want none", n)
			}
			if n := len(r.snapshots(id)) - snaps; n != 0 {
				t.Errorf("%d snapshots taken, want none", n)
			}
			added := r.audit.list()[audits:]
			if len(added) != 1 || added[0].Action != AuditModsRefused {
				t.Errorf("audit entries %+v, want one %s", added, AuditModsRefused)
			}
		})
	}
}

// SPEC 5.1, 6.5, 12.9: every check before an operation that finds a world a
// newer Foreman wrote returns it as a refusal; a start's is audited as
// refused.
func TestNewerWorldPreChecksAreRefusals(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	snap, err := r.worlds.TakeSnapshot(id, "before", admin.Username)
	if err != nil {
		t.Fatal(err)
	}
	r.start(id)
	r.writeNewerFormat(id)
	audits := len(r.audit.list())

	_, err = r.c.Restore(context.Background(), id, admin, snap.Name, StopOptions{})
	if !errors.Is(err, world.ErrNewerFormat) || !IsRefusal(err) {
		t.Errorf("Restore = %v (refusal %t), want ErrNewerFormat as a refusal", err, IsRefusal(err))
	}
	err = r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
	if !errors.Is(err, world.ErrNewerFormat) || !IsRefusal(err) {
		t.Errorf("Restart = %v (refusal %t), want ErrNewerFormat as a refusal", err, IsRefusal(err))
	}
	added := r.audit.list()[audits:]
	if len(added) != 1 || added[0].Action != AuditRestartRefused {
		t.Errorf("audit entries %+v, want one %s", added, AuditRestartRefused)
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("game state %q after the refusals, want it still running", st.State)
	}
}

// SPEC 5.1, 12.9: ErrNewerFormat is a refusal only when a check before the
// operation wraps it; the same error from inside one, such as a start's own
// check in launchLocked or a world writer's, is that operation failing.
func TestNewerFormatInsideAnOperationIsAFailure(t *testing.T) {
	for _, err := range []error{world.ErrNewerFormat, fmt.Errorf("apply the mod change: %w", world.ErrNewerFormat)} {
		if IsRefusal(err) {
			t.Errorf("IsRefusal(%v) is true, want a failure", err)
		}
	}
	if err := Refusal(world.ErrNewerFormat); !IsRefusal(err) || !errors.Is(err, world.ErrNewerFormat) {
		t.Errorf("Refusal(ErrNewerFormat): refusal %t, is %t", IsRefusal(err), errors.Is(err, world.ErrNewerFormat))
	}
	// checkFailed audits an unwrapped one as the action itself.
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	audits := len(r.audit.list())
	_ = r.c.checkFailed(context.Background(), admin, AuditMods, id, "x", world.ErrNewerFormat)
	added := r.audit.list()[audits:]
	if len(added) != 1 || added[0].Action != AuditMods {
		t.Errorf("audit entries %+v, want one %s", added, AuditMods)
	}
}

// SPEC 5.1, 6.5: a restore of a running world whose own world.json cannot
// be read is refused before the stop, as a rollback is: the check cannot
// show the world is not a newer Foreman's, and a refusal found after the
// stop would kick its players for nothing.
func TestUnreadableWorldRestoreLeavesTheGameRunning(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	snap, err := r.worlds.TakeSnapshot(id, "before", admin.Username)
	if err != nil {
		t.Fatal(err)
	}
	r.start(id)
	// Replaced, not written through: the snapshot's copy may share its
	// inode with the live world's.
	p := filepath.Join(r.worldDir(id), world.MetaFile)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil { //nolint:gosec // a test's own temp folder
		t.Fatal(err)
	}
	audits := len(r.audit.list())
	saves := countOf(r.commands(id), "/server-save")

	if _, err := r.c.Restore(context.Background(), id, admin, snap.Name, StopOptions{}); err == nil {
		t.Fatal("Restore = nil, want the read's error")
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("game state %q after the refusal, want it still running", st.State)
	}
	if n := countOf(r.commands(id), "/server-save") - saves; n != 0 {
		t.Errorf("%d saves asked for, want none", n)
	}
	if added := r.audit.list()[audits:]; len(added) != 0 {
		t.Errorf("audit entries %+v for a refused restore, want none", added)
	}
}
