package game

import (
	"context"
	"errors"
	"os"
	"testing"
)

// SPEC 6.5, 6.6: a running world whose folder is missing was moved aside,
// not deleted. Restore refuses it with its own reason before the stop: the
// game keeps running, no save is asked for, and the folder is not made
// again from an older snapshot with no undo.
func TestRestoreRefusesARunningWorldWhoseFolderIsMissing(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	snap, err := r.worlds.TakeSnapshot(id, "before", admin.Username)
	if err != nil {
		t.Fatal(err)
	}
	r.start(id)
	aside := r.worldDir(id) + "-aside"
	if err := os.Rename(r.worldDir(id), aside); err != nil {
		t.Fatal(err)
	}
	saves := countOf(r.commands(id), "/server-save")

	_, err = r.c.Restore(context.Background(), id, admin, snap.Name, StopOptions{})
	if !errors.Is(err, ErrFolderMissing) || !IsRefusal(err) {
		t.Fatalf("Restore = %v (refusal %t), want ErrFolderMissing as a refusal", err, IsRefusal(err))
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("game state %q after the refusal, want it still running", st.State)
	}
	if n := countOf(r.commands(id), "/server-save") - saves; n != 0 {
		t.Errorf("%d saves asked for, want none", n)
	}
	if _, err := os.Lstat(r.worldDir(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused restore made the world's folder again: %v", err)
	}
	if _, err := r.worlds.Snapshot(id, snap.Name); err != nil {
		t.Errorf("the snapshot: %v", err)
	}
}
