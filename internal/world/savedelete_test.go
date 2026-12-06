package world

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func notRunning() (string, bool) { return "", false }

func saveThere(t *testing.T, m *Manager, id, name string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(m.dirs.Worlds, id, SavesDir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// SPEC 5.11, 6.2: deleting a save takes the automatic snapshot first, which
// holds the save, then records the delete, then removes only that file.
func TestDeleteSaveSnapshotsAuditsThenRemoves(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	dir := filepath.Join(m.dirs.Worlds, id)
	putSave(t, dir, "old.zip", "old", t0)
	var order []string
	snap, err := m.DeleteSave(id, "old.zip", "alice", notRunning, func() error {
		snaps, _ := m.Snapshots(id)
		if len(snaps) != 1 || snaps[0].Reason != ReasonSaveDelete {
			t.Errorf("audit ran before the snapshot: %+v", snaps)
		}
		if !saveThere(t, m, id, "old.zip") {
			t.Error("the save went before the audit entry")
		}
		order = append(order, "audit")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 1 || saveThere(t, m, id, "old.zip") || !saveThere(t, m, id, "base.zip") {
		t.Errorf("after the delete: audit %v, old there %v, base there %v", order, saveThere(t, m, id, "old.zip"), saveThere(t, m, id, "base.zip"))
	}
	if snap.Reason != ReasonSaveDelete || snap.Label != LabelBeforeSaveDelete || snap.TakenBy != "alice" {
		t.Errorf("snapshot %+v", snap.Manifest)
	}
	if !snap.Automatic() {
		t.Error("the snapshot is not automatic, so retention never removes it")
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Snapshots, id, snap.Name, SavesDir, "old.zip")); err != nil {
		t.Errorf("the snapshot does not hold the deleted save: %v", err)
	}
}

// SPEC 5.11: the refusals change nothing, and take no snapshot.
func TestDeleteSaveRefusals(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	dir := filepath.Join(m.dirs.Worlds, id)
	putSave(t, dir, "_autosave1.tmp.zip", "half", t0)
	if err := os.WriteFile(filepath.Join(m.dirs.Worlds, id, "secret.zip"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, SavesDir, "folder.zip"), 0o700); err != nil {
		t.Fatal(err)
	}
	running := func(loaded string) RunningSave { return func() (string, bool) { return loaded, true } }
	noAudit := func() error { t.Error("audited a refused delete"); return nil }
	cases := []struct {
		what, id, name string
		running        RunningSave
		want           error
	}{
		{"still being written", id, "_autosave1.tmp.zip", notRunning, ErrSaveWriting},
		{"the running game's save", id, "base.zip", running("base.zip"), ErrSaveInUse},
		{"running, loaded save unknown", id, "base.zip", running(""), ErrSaveLoadUnknown},
		{"missing", id, "gone.zip", notRunning, ErrSaveNotFound},
		{"climbs out", id, "../secret.zip", notRunning, ErrSaveNotFound},
		{"a path", id, "saves/base.zip", notRunning, ErrSaveNotFound},
		{"not a zip", id, "notes.txt", notRunning, ErrSaveNotFound},
		{"a folder", id, "folder.zip", notRunning, ErrSaveNotFound},
		{"no such world", "nope", "base.zip", notRunning, os.ErrNotExist},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			if _, err := m.DeleteSave(c.id, c.name, "alice", c.running, noAudit); !errors.Is(err, c.want) {
				t.Errorf("err %v, want %v", err, c.want)
			}
		})
	}
	if !saveThere(t, m, id, "base.zip") || !saveThere(t, m, id, "_autosave1.tmp.zip") {
		t.Error("a refused delete removed a save")
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Worlds, id, "secret.zip")); err != nil {
		t.Error("a delete reached outside the saves folder")
	}
	if snaps, _ := m.Snapshots(id); len(snaps) != 0 {
		t.Errorf("a refused delete took snapshots: %d", len(snaps))
	}
	// Another save of a running game whose loaded save is known can go.
	putSave(t, dir, "other.zip", "other", t0)
	if _, err := m.DeleteSave(id, "other.zip", "alice", running("base.zip"), func() error { return nil }); err != nil {
		t.Errorf("another save of a running game: %v", err)
	}
}

// SPEC 5.11, 12.9: when the audit entry cannot be written, nothing is
// removed; a busy world or a newer Foreman's world is refused.
func TestDeleteSaveStopsOnAuditBusyAndNewer(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	boom := errors.New("the database is gone")
	if _, err := m.DeleteSave(id, "base.zip", "alice", notRunning, func() error { return boom }); !errors.Is(err, boom) {
		t.Errorf("audit failure: %v", err)
	}
	if !saveThere(t, m, id, "base.zip") {
		t.Error("the save went without an audit entry")
	}
	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteSave(id, "base.zip", "alice", notRunning, func() error { return nil }); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	unlock()
	if err := os.WriteFile(filepath.Join(m.dirs.Worlds, id, MetaFile), []byte(`{"format_version":9,"name":"Future"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteSave(id, "base.zip", "alice", notRunning, func() error { return nil }); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("newer: %v", err)
	}
	if !saveThere(t, m, id, "base.zip") {
		t.Error("a refused delete removed the save")
	}
}

// SPEC 6.2, 12.9: when the game writes the save again after the snapshot,
// the snapshot no longer holds what the delete would remove, so the save is
// kept, with its new content, and no delete is recorded. The rewrite may
// come before the first look or after it, just before the last.
func TestDeleteSaveRefusesASaveWrittenAfterTheSnapshot(t *testing.T) {
	for _, when := range []string{"before the first look", "before the last look"} {
		t.Run(when, func(t *testing.T) {
			m, _ := newTestManager(t)
			id := seedWorld(t, m)
			dir := filepath.Join(m.dirs.Worlds, id)
			putSave(t, dir, "_autosave1.zip", "first", t0)
			rewrite := func() {
				p := filepath.Join(dir, SavesDir, "_autosave1.zip")
				// The game writes a new file and renames it into place.
				tmp := p + ".new"
				if err := os.WriteFile(tmp, []byte("second, longer"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, p); err != nil {
					t.Fatal(err)
				}
			}
			if when == "before the first look" {
				m.afterSaveDeleteSnapshot = rewrite
			} else {
				m.beforeSaveDeleteLastCheck = rewrite
			}
			audited := false
			if _, err := m.DeleteSave(id, "_autosave1.zip", "alice", notRunning, func() error { audited = true; return nil }); !errors.Is(err, ErrSaveChanged) {
				t.Fatalf("err %v, want ErrSaveChanged", err)
			}
			b, err := os.ReadFile(filepath.Join(dir, SavesDir, "_autosave1.zip")) //nolint:gosec // a test temp folder
			if err != nil || string(b) != "second, longer" {
				t.Errorf("the rewritten save: %q, %v", b, err)
			}
			if audited {
				t.Error("a kept save was audited as deleted")
			}
		})
	}
}
