package world

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// SPEC 5.1, 6.5: a restore without a controller, as the snapshot pages and
// the deleted-worlds page run it, refuses a snapshot whose world.json cannot
// be read, or that a newer Foreman wrote, by the same rule as
// CheckSnapshotFormat: before anything is written, with the read's error or
// ErrNewerFormat, never as a damaged snapshot found later. That holds for a
// live world and for a deleted one.
func TestRestoreRefusesAnUnreadableOrNewerSnapshot(t *testing.T) {
	cases := []struct {
		name string
		meta []byte // nil removes the snapshot's world.json
		want func(error) bool
	}{
		{"missing", nil, func(err error) bool { return errors.Is(err, os.ErrNotExist) }},
		{"not json", []byte("not json"), func(err error) bool { return err != nil && !errors.Is(err, ErrNewerFormat) }},
		{"newer", []byte(`{"format_version": 99, "name": "Second"}`), func(err error) bool { return errors.Is(err, ErrNewerFormat) }},
	}
	for _, deleted := range []bool{false, true} {
		for _, tc := range cases {
			label := tc.name
			if deleted {
				label += " deleted"
			}
			t.Run(label, func(t *testing.T) {
				m, _ := newTestManager(t)
				seedWorld(t, m)
				id := seedSecond(t, m)
				var snap Snapshot
				if deleted {
					if err := m.Delete(t.Context(), id, "Second", "a"); err != nil {
						t.Fatal(err)
					}
					list, err := m.Snapshots(id)
					if err != nil || len(list) != 1 {
						t.Fatalf("snapshots %v, %v", list, err)
					}
					snap = list[0]
				} else {
					var err error
					if snap, err = m.TakeSnapshot(id, "first", "alice"); err != nil {
						t.Fatal(err)
					}
				}
				// Replaced, not written through: the snapshot's copy may
				// share its inode with the live world's.
				p := filepath.Join(m.Dirs().Snapshots, id, snap.Name, MetaFile)
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if tc.meta != nil {
					if err := os.WriteFile(p, tc.meta, 0o600); err != nil { //nolint:gosec // a test temp folder
						t.Fatal(err)
					}
				}
				snaps, err := m.Snapshots(id)
				if err != nil {
					t.Fatal(err)
				}

				_, err = m.Restore(context.Background(), id, snap.Name, "bob")
				if !tc.want(err) {
					t.Errorf("restore = %v, want the snapshot's format refused", err)
				}
				if _, ok := errors.AsType[*DamagedError](err); ok {
					t.Errorf("restore = %v, want the format refused before the files are checked", err)
				}
				if after, _ := m.Snapshots(id); len(after) != len(snaps) {
					t.Errorf("%d snapshots after the refusal, want %d: nothing is written", len(after), len(snaps))
				}
				if _, err := os.Stat(filepath.Join(m.dirs.Worlds, id)); deleted != errors.Is(err, os.ErrNotExist) {
					t.Errorf("world folder after the refusal: %v (deleted %t)", err, deleted)
				}
			})
		}
	}
}
