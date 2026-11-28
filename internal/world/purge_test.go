package world

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// deleteAt deletes world id at the given time, with earlier snapshots
// taken a minute apart before it.
func deleteAt(t *testing.T, m *Manager, id, name string, at time.Time, earlier int) {
	t.Helper()
	now := at.Add(-time.Duration(earlier+1) * time.Minute)
	m.now = func() time.Time { return now }
	for range earlier {
		if _, err := m.TakeSnapshot(id, "", "a"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	now = at
	if err := m.Delete(t.Context(), id, name, "a"); err != nil {
		t.Fatal(err)
	}
}

// SPEC 6.2, fail safe: when the final snapshot fails, the world and every
// snapshot it had stay, and no delete time is recorded.
func TestDeleteWithFailedFinalSnapshotKeepsEarlierSnapshots(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any file")
	}
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	if _, err := m.TakeSnapshot(id, "earlier", "a"); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(m.dirs.Worlds, id, "config", "zz-unreadable.json")
	writeAt(t, bad, "x", t0)
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(t.Context(), id, "Second", "a"); err == nil {
		t.Fatal("delete went ahead although the snapshot failed")
	}
	if list, _ := m.Snapshots(id); len(list) != 1 || list[0].Label != "earlier" {
		t.Errorf("snapshots %+v, want the earlier one only", list)
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Worlds, id, MetaFile)); err != nil {
		t.Errorf("world was changed: %v", err)
	}
}

// Fail safe: when an earlier snapshot cannot be removed after the folder is
// gone, the delete stops there, the final snapshot and the rest stay, and
// the world stays listed under Deleted worlds.
func TestDeleteKeepsFinalSnapshotWhenAnOtherCannotGo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	now := t0
	m.now = func() time.Time { return now }
	first, err := m.TakeSnapshot(id, "first", "a")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := m.TakeSnapshot(id, "second", "a"); err != nil {
		t.Fatal(err)
	}
	// The oldest snapshot's config folder cannot be emptied, so removing
	// it fails; the folders are removed oldest first.
	stuck := filepath.Join(m.dirs.Snapshots, id, first.Name, "config")
	if err := os.Chmod(stuck, 0o500); err != nil { //nolint:gosec // a test folder made read-only on purpose
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.Walk(m.dirs.Snapshots, func(p string, _ os.FileInfo, _ error) error {
			return os.Chmod(p, 0o700) //nolint:gosec // a test folder, made removable again
		})
	})

	now = now.Add(time.Minute)
	if err := m.Delete(t.Context(), id, "Second", "a"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(m.dirs.Worlds, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("world folder still there: %v", err)
	}
	deleted, err := m.Deleted()
	if err != nil || len(deleted) != 1 {
		t.Fatalf("deleted = %v, %v", deleted, err)
	}
	var labels []string
	for _, s := range deleted[0].Snapshots {
		labels = append(labels, s.Label)
	}
	if len(labels) != 2 || labels[0] != LabelBeforeDelete || labels[1] != "second" {
		t.Errorf("snapshots left = %v, want the final one and \"second\"", labels)
	}
}

// SPEC 6.6: a deleted world is due for its purge exactly 30 days after the
// delete, not a moment before.
func TestPurgeIsDueAtThirtyDays(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	at := t0.Add(30 * 24 * time.Hour)
	if due, err := m.DuePurges(at.Add(-time.Nanosecond)); err != nil || len(due) != 0 {
		t.Errorf("a moment before 30 days: due = %v, %v", due, err)
	}
	due, err := m.DuePurges(at)
	if err != nil || len(due) != 1 || due[0].ID != id {
		t.Fatalf("at 30 days: due = %v, %v", due, err)
	}
	if !due[0].PurgeAt().Equal(at) {
		t.Errorf("purge at %v, want %v", due[0].PurgeAt(), at)
	}
}

// SPEC 6.6: a world deleted before Foreman recorded delete times starts its
// 30 days when Foreman first sees it, records that durably, and keeps its
// extra snapshots until then.
func TestLegacyDeletedWorldGetsThirtyDaysFromFirstSight(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	for range 3 {
		if _, err := m.TakeSnapshot(id, "", "a"); err != nil {
			t.Fatal(err)
		}
	}
	// What an older Foreman left: the folder gone, every snapshot kept,
	// no delete time.
	if err := m.removeWorld(id); err != nil {
		t.Fatal(err)
	}
	seen := t0.Add(400 * 24 * time.Hour)
	m.now = func() time.Time { return seen }
	if due, err := m.DuePurges(seen); err != nil || len(due) != 0 {
		t.Fatalf("first sight: due = %v, %v", due, err)
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Snapshots, id, DeletedFile)); err != nil {
		t.Fatalf("first sight was not recorded: %v", err)
	}

	later := seen.Add(29 * 24 * time.Hour)
	m.now = func() time.Time { return later }
	deleted, err := m.Deleted()
	if err != nil || len(deleted) != 1 {
		t.Fatalf("deleted = %v, %v", deleted, err)
	}
	if !deleted[0].DeletedAt.Equal(seen) || len(deleted[0].Snapshots) != 3 {
		t.Errorf("deleted at %v with %d snapshots, want %v with 3", deleted[0].DeletedAt, len(deleted[0].Snapshots), seen)
	}
	if due, _ := m.DuePurges(seen.Add(30*24*time.Hour - time.Second)); len(due) != 0 {
		t.Errorf("purged before 30 days from first sight: %v", due)
	}
	if due, _ := m.DuePurges(seen.Add(30 * 24 * time.Hour)); len(due) != 1 {
		t.Errorf("not due at 30 days from first sight: %v", due)
	}
}

// SPEC 6.6: a delete time that cannot be read starts the clock again
// rather than purging early.
func TestUnreadableDeleteTimeStartsTheClockNow(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	if err := os.WriteFile(filepath.Join(m.dirs.Snapshots, id, DeletedFile), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	seen := t0.Add(90 * 24 * time.Hour)
	m.now = func() time.Time { return seen }
	if due, err := m.DuePurges(seen); err != nil || len(due) != 0 {
		t.Errorf("due = %v, %v", due, err)
	}
	deleted, _ := m.Deleted()
	if len(deleted) != 1 || !deleted[0].DeletedAt.Equal(seen) {
		t.Errorf("deleted = %+v, want the clock started at %v", deleted, seen)
	}
}

// SPEC 5.10: delete for good removes every snapshot left, damaged ones
// included, after the caller's check; the world leaves the list.
func TestDeleteForGoodRemovesEverySnapshot(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	// Snapshots an older Foreman kept, one of them damaged.
	damaged := filepath.Join(m.dirs.Snapshots, id, "20200101T000000Z")
	if err := os.MkdirAll(damaged, 0o750); err != nil {
		t.Fatal(err)
	}
	var seen DeletedWorld
	if err := m.DeleteForGood(id, func(d DeletedWorld) error { seen = d; return nil }); err != nil {
		t.Fatal(err)
	}
	if seen.ID != id || seen.Name != "Second" || len(seen.Snapshots) != 1 {
		t.Errorf("before saw %+v", seen)
	}
	entries, err := os.ReadDir(filepath.Join(m.dirs.Snapshots, id))
	if err != nil {
		t.Fatalf("the id's folder must stay: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("left in the folder, delete time included: %v", entries)
	}
	if d, _ := m.Deleted(); len(d) != 0 {
		t.Errorf("still listed: %v", d)
	}
}

func TestDeleteForGoodRefusals(t *testing.T) {
	m, _ := newTestManager(t)
	live := seedWorld(t, m)
	if _, err := m.TakeSnapshot(live, "", "a"); err != nil {
		t.Fatal(err)
	}
	ok := func(DeletedWorld) error { return nil }
	for _, id := range []string{live, "nope", "../x"} {
		if err := m.DeleteForGood(id, ok); !errors.Is(err, ErrNotDeleted) {
			t.Errorf("%q: %v, want ErrNotDeleted", id, err)
		}
	}
	if list, _ := m.Snapshots(live); len(list) != 1 {
		t.Errorf("a live world's snapshot went: %v", list)
	}

	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	stop := errors.New("stop")
	if err := m.DeleteForGood(id, func(DeletedWorld) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("before's error: %v", err)
	}
	unlock, _ := m.Lock(id)
	if err := m.DeleteForGood(id, ok); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	unlock()
	if d, _ := m.Deleted(); len(d) != 1 || len(d[0].Snapshots) != 1 {
		t.Errorf("a refusal removed snapshots: %v", d)
	}
}

// Nothing piles up: once a deleted world's last snapshot is deleted by
// hand (SPEC 6.12), it leaves the list and its delete time goes too.
func TestDeletingTheLastSnapshotByHandForgetsTheWorld(t *testing.T) {
	m, _ := newTestManager(t)
	seedWorld(t, m)
	id := seedSecond(t, m)
	deleteAt(t, m, id, "Second", t0, 0)
	list, _ := m.Snapshots(id)
	if len(list) != 1 {
		t.Fatalf("snapshots %v", list)
	}
	if err := m.DeleteSnapshot(id, list[0].Name, func(Snapshot) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(m.dirs.Snapshots, id, DeletedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the delete time stayed: %v", err)
	}
	if d, _ := m.Deleted(); len(d) != 0 {
		t.Errorf("still listed: %v", d)
	}
}
