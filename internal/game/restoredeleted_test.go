package game

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.10, 6.5: a restore confirmed for a deleted world acts only on a
// deleted world. Two admins restore the same deleted world: the first
// request has checked the world is deleted but has not yet taken its lock
// when the second restores it and starts its game. The first must then be
// refused under the lock, and leave the live world and its game alone.
func TestRestoreDeletedRefusesAWorldRestoredMeanwhile(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.newWorld("Home") // the first world is the active one, which no delete takes
	id := r.newWorld("Alpha")
	if err := r.worlds.Delete(context.Background(), id, "Alpha", admin.Username); err != nil {
		t.Fatal(err)
	}
	deleted, err := r.worlds.Deleted()
	if err != nil || len(deleted) != 1 || len(deleted[0].Snapshots) == 0 {
		t.Fatalf("deleted worlds %v, %v; want Alpha with its final snapshot", deleted, err)
	}
	snap := deleted[0].Snapshots[0].Name

	// The other admin's restore and start run just before the first
	// request takes the world's lock.
	other := true
	r.worlds.SetLockYield(func(lockID string) func() {
		if lockID == id && other {
			other = false
			if _, err := r.c.Restore(context.Background(), id, admin, snap, StopOptions{}); err != nil {
				t.Errorf("the other admin's restore: %v", err)
			}
			if err := r.store.SetActiveWorld(context.Background(), id, time.Now()); err != nil {
				t.Fatal(err)
			}
			r.start(id)
		}
		return r.c.beginStartSaveCopies(lockID)
	})
	restores := countOf(r.actions(), AuditRestore)
	saves := countOf(r.commands(id), "/server-save")

	_, err = r.c.RestoreDeleted(context.Background(), id, admin, snap, StopOptions{})
	if !errors.Is(err, world.ErrNotDeleted) {
		t.Fatalf("RestoreDeleted = %v, want world.ErrNotDeleted", err)
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("game state %q after the refusal, want it still running", st.State)
	}
	if n := countOf(r.actions(), AuditRestore) - restores; n != 1 {
		t.Errorf("%d restores recorded, want only the other admin's", n)
	}
	if n := countOf(r.commands(id), "/server-save") - saves; n != 0 {
		t.Errorf("%d saves asked for, want none", n)
	}
}

// SPEC 6.5: a deleted world is still restored by RestoreDeleted.
func TestRestoreDeletedRestoresADeletedWorld(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.newWorld("Home") // the first world is the active one, which no delete takes
	id := r.newWorld("Alpha")
	if err := r.worlds.Delete(context.Background(), id, "Alpha", admin.Username); err != nil {
		t.Fatal(err)
	}
	deleted, err := r.worlds.Deleted()
	if err != nil || len(deleted) != 1 {
		t.Fatalf("deleted worlds %v, %v", deleted, err)
	}
	if _, err := r.c.RestoreDeleted(context.Background(), id, admin, deleted[0].Snapshots[0].Name, StopOptions{}); err != nil {
		t.Fatalf("RestoreDeleted = %v", err)
	}
	if err := r.worlds.FolderThere(id); err != nil {
		t.Errorf("the world's folder after the restore: %v", err)
	}
}
