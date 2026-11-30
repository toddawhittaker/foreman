package game

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.1, 6.5: a restore whose snapshot's world.json cannot be read
// cannot be shown safe to put back, so it is refused before anything else
// happens, as a newer Foreman's snapshot is: the running game keeps
// running, no restore is audited, and no container is touched.
func TestUnreadableSnapshotRestoreLeavesTheGameRunning(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	snap, err := r.worlds.TakeSnapshot(id, "unreadable", admin.Username)
	if err != nil {
		t.Fatal(err)
	}
	// Replaced, not written through: the snapshot's copy may share its
	// inode with the live world's.
	p := filepath.Join(r.worlds.Dirs().Snapshots, id, snap.Name, world.MetaFile)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil { //nolint:gosec // a test's own temp folder
		t.Fatal(err)
	}
	r.start(id)
	audits := len(r.audit.list())
	calls := len(r.calls("POST /containers/"))

	_, err = r.c.Restore(context.Background(), id, admin, snap.Name, StopOptions{})
	if err == nil || errors.Is(err, world.ErrNewerFormat) {
		t.Fatalf("restore = %v, want the read's error", err)
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("game state %q after the refusal, want it still running", st.State)
	}
	if added := r.audit.list()[audits:]; len(added) != 0 {
		t.Errorf("audit entries %+v for a refused restore, want none", added)
	}
	if n := len(r.calls("POST /containers/")) - calls; n != 0 {
		t.Errorf("%d container calls for a refused restore, want none", n)
	}
	if c := r.container(id); c.Status != "running" {
		t.Errorf("the game's container is %q, want it still running", c.Status)
	}
}
