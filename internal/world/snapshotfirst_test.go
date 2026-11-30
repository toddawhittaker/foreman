package world

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// taken stands in for the snapshot a caller takes of world id before a
// write, in the operation that makes it, for tests of what the writer does
// once that snapshot exists. It takes the world's lock for the test when no
// operation holds it, as a caller does, since a snapshot taken with no lock
// held never passes a writer.
func taken(t *testing.T, m *Manager, id string) Snapshot {
	t.Helper()
	heldFor(t, m, id)
	return m.issued(id, Snapshot{})
}

// applyModsLocked is one mod change in an operation of its own, which ends
// before the test's next call takes the world's lock.
func applyModsLocked(t *testing.T, m *Manager, id string, change ModChange) error {
	t.Helper()
	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	return m.ApplyModsHeld(id, taken(t, m, id), change, fingerprint(t, m, id))
}

// heldFor holds world id's lock until the test ends, as the operation a
// caller of a Held method is in, unless an operation already holds it.
func heldFor(t *testing.T, m *Manager, id string) {
	t.Helper()
	if m.locks.holder(id) != 0 {
		return
	}
	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
}

// worldTree is every file of a world with its content, so a test can see
// that nothing was written.
func worldTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // the test's own temp folder
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		out[p] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// snapshotWriters are the writers that must follow a snapshot of the world
// they change (SPEC 6.2). Each makes a change that would otherwise succeed.
var snapshotWriters = []struct {
	name  string
	write func(t *testing.T, m *Manager, id string, before Snapshot) error
}{
	{"ApplyModsHeld", func(t *testing.T, m *Manager, id string, before Snapshot) error {
		return m.ApplyModsHeld(id, before, ModChange{Enabled: map[string]bool{"flib": false}}, fingerprint(t, m, id))
	}},
	{"SetGameVersionHeld", func(t *testing.T, m *Manager, id string, before Snapshot) error {
		return m.SetGameVersionHeld(id, before, "2.1.24")
	}},
	{"ApplyAutosaveTidyHeld", func(t *testing.T, m *Manager, id string, before Snapshot) error {
		plan, ok, err := m.PlanAutosaveTidyHeld(id, 2, "")
		if err != nil || !ok {
			t.Fatalf("plan: ok %v, err %v", ok, err)
		}
		return m.ApplyAutosaveTidyHeld(id, before, plan)
	}},
	{"writeConfigHeld", func(t *testing.T, m *Manager, id string, before Snapshot) error {
		return m.writeConfigHeld(id, before, ServerSettingsFile, []byte(`{"name":"changed"}`))
	}},
}

// snapshotFirstWorld is a stopped world each of the snapshotWriters can
// change, and a second world in the same manager.
func snapshotFirstWorld(t *testing.T) (m *Manager, id, dir, other string) {
	t.Helper()
	m, id, dir = checkWorld(t, "2.0.77", false)
	putModFor(t, dir, "flib", "0.16.1", "2.0")
	for n := 1; n <= 4; n++ {
		putSave(t, dir, autosaveName(n), autosaveName(n), tidyBase.Add(time.Duration(n)*time.Minute))
	}
	other, err := m.Create(t.Context(), "Other", "2.0.77", false)
	if err != nil {
		t.Fatal(err)
	}
	return m, id, dir, other
}

// SPEC 6.2: a writer refuses, writing nothing, unless it is handed the
// snapshot Foreman just took of that world in the same operation. A zero
// Snapshot, a snapshot of another world, one only read back from disk, one
// kept from an earlier operation and one another manager took are each
// refused.
func TestWritersRefuseWithoutTheirSnapshot(t *testing.T) {
	cases := []struct {
		name   string
		before func(t *testing.T, m *Manager, id, other string) Snapshot
	}{
		{"no snapshot", func(*testing.T, *Manager, string, string) Snapshot { return Snapshot{} }},
		{"a snapshot of another world", func(t *testing.T, m *Manager, _, other string) Snapshot {
			s, err := m.AutoSnapshot(other, ReasonMods, LabelBeforeMods, "alice")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}},
		{"a snapshot read back from disk", func(t *testing.T, m *Manager, id, _ string) Snapshot {
			s, err := m.AutoSnapshot(id, ReasonMods, LabelBeforeMods, "alice")
			if err != nil {
				t.Fatal(err)
			}
			listed, err := m.Snapshot(id, s.Name)
			if err != nil {
				t.Fatal(err)
			}
			return listed
		}},
		{"a snapshot kept from an earlier operation", func(t *testing.T, m *Manager, id, _ string) Snapshot {
			unlock, err := m.Lock(id)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			s, err := m.AutoSnapshot(id, ReasonMods, LabelBeforeMods, "alice")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}},
		{"a snapshot another manager took", func(t *testing.T, m *Manager, id, _ string) Snapshot {
			other, err := NewManager(m.dirs, &fakeActive{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Its operation is still open, so only the manager differs.
			unlock, err := other.Lock(id)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unlock)
			s, err := other.AutoSnapshot(id, ReasonMods, LabelBeforeMods, "alice")
			if err != nil {
				t.Fatal(err)
			}
			return s
		}},
	}
	for _, w := range snapshotWriters {
		for _, c := range cases {
			t.Run(w.name+"/"+c.name, func(t *testing.T) {
				m, id, dir, other := snapshotFirstWorld(t)
				before := c.before(t, m, id, other)
				was := worldTree(t, dir)
				// The writer runs in an operation of its own, as the game
				// layer calls it: holding the world's lock.
				unlock, err := m.Lock(id)
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				if err := w.write(t, m, id, before); !errors.Is(err, errNoSnapshotFirst) {
					t.Fatalf("%s = %v, want errNoSnapshotFirst", w.name, err)
				}
				if now := worldTree(t, dir); !maps.Equal(now, was) {
					t.Error("the world's files changed")
				}
			})
		}
	}
}

// SPEC 6.2: a snapshot taken with no lock held belongs to no operation, so a
// writer called with no lock refuses it too, writing nothing.
func TestWritersRefuseASnapshotTakenWithNoLock(t *testing.T) {
	for _, w := range snapshotWriters {
		t.Run(w.name, func(t *testing.T) {
			m, id, dir, _ := snapshotFirstWorld(t)
			before := m.issued(id, Snapshot{})
			was := worldTree(t, dir)
			if err := w.write(t, m, id, before); !errors.Is(err, errNoSnapshotFirst) {
				t.Fatalf("%s = %v, want errNoSnapshotFirst", w.name, err)
			}
			if now := worldTree(t, dir); !maps.Equal(now, was) {
				t.Error("the world's files changed")
			}
		})
	}
}

// SPEC 6.2: the snapshot just taken of the world lets each writer write.
func TestWritersWriteAfterTheirSnapshot(t *testing.T) {
	for _, w := range snapshotWriters {
		t.Run(w.name, func(t *testing.T) {
			m, id, dir, _ := snapshotFirstWorld(t)
			unlock, err := m.Lock(id)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			before, err := m.AutoSnapshot(id, ReasonMods, LabelBeforeMods, "alice")
			if err != nil {
				t.Fatal(err)
			}
			was := worldTree(t, dir)
			if err := w.write(t, m, id, before); err != nil {
				t.Fatalf("%s = %v", w.name, err)
			}
			if now := worldTree(t, dir); maps.Equal(now, was) {
				t.Error("nothing was written")
			}
		})
	}
}

// SPEC 9.4, ADR 0014: the next change of a run on a stopped world follows
// the snapshot from before the run's first change, and it passes.
func TestApplyModsAcceptsTheRunsSnapshot(t *testing.T) {
	m, id, _ := modRunWorld(t)
	first := stoppedChange(t, m, id, ModChange{Enabled: map[string]bool{"flib": false}})
	heldFor(t, m, id)
	reused, err := m.ModSnapshotHeld(id, "alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if reused.Name != first.Name {
		t.Fatalf("snapshot %s, want the run's %s", reused.Name, first.Name)
	}
	if err := m.ApplyModsHeld(id, reused, ModChange{Enabled: map[string]bool{"flib": true}}, fingerprint(t, m, id)); err != nil {
		t.Fatalf("ApplyModsHeld with the run's snapshot = %v", err)
	}
}
