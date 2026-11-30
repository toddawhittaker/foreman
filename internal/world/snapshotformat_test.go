package world

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// SPEC 5.1, 6.5, 10.4: a caller checks a snapshot's format before it stops
// the game for a restore or rollback. A snapshot a newer Foreman wrote is
// refused with ErrNewerFormat, and one whose world.json cannot be read is
// refused too, with the read's error, since the check cannot say it is
// safe to put back: a fault there must stop the action before the game
// is stopped, not after.
func TestCheckSnapshotFormatFailsClosed(t *testing.T) {
	m, _ := newTestManager(t)
	id, err := m.Create(context.Background(), "Base", "2.0.77", false)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := m.TakeSnapshot(id, "first", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CheckSnapshotFormat(id, snap.Name); err != nil {
		t.Fatalf("a snapshot this Foreman wrote: %v, want nil", err)
	}
	p := filepath.Join(m.Dirs().Snapshots, id, snap.Name, MetaFile)
	// The snapshot's world.json may share its inode with the live world's,
	// so it is replaced, not written through.
	replace := func(b []byte) {
		t.Helper()
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		if b == nil {
			return
		}
		if err := os.WriteFile(p, b, 0o600); err != nil { //nolint:gosec // a test temp folder
			t.Fatal(err)
		}
	}
	replace([]byte(`{"format_version": 2, "name": "Base"}`))
	if err := m.CheckSnapshotFormat(id, snap.Name); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("a newer Foreman's snapshot: %v, want ErrNewerFormat", err)
	}
	replace([]byte(`not json`))
	if err := m.CheckSnapshotFormat(id, snap.Name); err == nil || errors.Is(err, ErrNewerFormat) {
		t.Errorf("a world.json that cannot be read: %v, want the read's error", err)
	}
	replace(nil)
	if err := m.CheckSnapshotFormat(id, snap.Name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing world.json: %v, want the read's error", err)
	}
	if err := m.CheckSnapshotFormat(id, "no-such-snapshot"); err == nil {
		t.Error("a missing snapshot: nil, want an error")
	}
}
