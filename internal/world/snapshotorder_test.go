package world

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// These tests pin the order of a world's snapshots (SPEC 6.4, 6.6, 10.4,
// ADR 0040): the order they were taken in, whatever the clock said.

// settableManager is a test manager whose clock reads whatever *at holds.
func settableManager(t *testing.T) (*Manager, *time.Time) {
	t.Helper()
	m := tickingManager(t)
	at := t0
	m.now = func() time.Time { return at }
	return m, &at
}

func snapshotNames(t *testing.T, m *Manager, id string) []string {
	t.Helper()
	list, err := m.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range list {
		out = append(out, s.Name)
	}
	return out
}

// SPEC 10.4: after the clock moves back between two updates, rollback still
// picks the "Before update" snapshot of the later update.
func TestRollbackAfterTheClockMovedBack(t *testing.T) {
	m, at := settableManager(t)
	id := updateWorld(t, m, "2.0.77", "save at 2.0.77")
	*at = t0.Add(time.Hour)
	update(t, m, id, "2.1.23")
	*at = t0.Add(time.Minute) // the clock moved back
	second := update(t, m, id, "2.1.24")

	snap, version, err := m.RollbackTarget(id)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Name != second.Name || version != "2.1.23" {
		t.Errorf("RollbackTarget = %s at %s, want %s at 2.1.23", snap.Name, version, second.Name)
	}
}

// SPEC 6.6: retention removes the snapshot taken first, not the one whose
// clock reading is oldest.
func TestRetentionAfterTheClockMovedBack(t *testing.T) {
	m, at := settableManager(t)
	m.SetKeepAutomatic(2)
	id := updateWorld(t, m, "2.0.77", "save")
	auto := func(when time.Duration) Snapshot {
		*at = t0.Add(when)
		s, err := m.AutoSnapshot(id, ReasonBeforeRestore, LabelBeforeRestore, "alice")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := auto(time.Hour)
	second := auto(time.Minute) // the clock moved back
	third := auto(2 * time.Minute)

	got := snapshotNames(t, m, id)
	if want := []string{third.Name, second.Name}; !slices.Equal(got, want) {
		t.Errorf("snapshots kept %v, want %v (the first, %s, removed)", got, want, first.Name)
	}
}

// ADR 0040: a snapshot written before snapshots were numbered sorts by its
// time, below every numbered one, and the numbers go on from the highest
// one there is.
func TestUnnumberedSnapshotsSortBelowNumberedOnes(t *testing.T) {
	m, at := settableManager(t)
	id := updateWorld(t, m, "2.0.77", "save")
	take := func(when time.Duration) Snapshot {
		*at = t0.Add(when)
		s, err := m.TakeSnapshot(id, "mine", "alice")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	oldA := take(2 * time.Hour)
	oldB := take(3 * time.Hour)
	for _, s := range []Snapshot{oldA, oldB} {
		unnumber(t, m, id, s.Name)
	}
	newC := take(time.Hour)
	newD := take(time.Minute)

	want := []string{newD.Name, newC.Name, oldB.Name, oldA.Name}
	if got := snapshotNames(t, m, id); !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

// unnumber rewrites a snapshot's snapshot.json as a Foreman from before
// snapshots were numbered wrote it.
func unnumber(t *testing.T, m *Manager, id, name string) {
	t.Helper()
	p := filepath.Join(m.dirs.Snapshots, id, name, ManifestFile)
	b, err := os.ReadFile(p) //nolint:gosec // the test's own temp folder
	if err != nil {
		t.Fatal(err)
	}
	var man map[string]any
	if err := json.Unmarshal(b, &man); err != nil {
		t.Fatal(err)
	}
	delete(man, "seq")
	if b, err = json.Marshal(man); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
