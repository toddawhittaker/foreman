package world

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"
)

// ErrActive is returned when deleting the active world (SPEC 5.10).
var ErrActive = errors.New("this is the active world, and the active world cannot be deleted")

// ErrUnreadable is returned when a world's world.json cannot be read. Fail
// safe: the world is not deleted.
var ErrUnreadable = errors.New("this world's world.json cannot be read, so Foreman will not delete it")

// ErrWrongName is returned when the name typed to confirm a delete does not
// match the world's name.
var ErrWrongName = errors.New("the name typed does not match the world's name")

// Delete removes a world's folder (SPEC 5.10). typedName must equal the
// world's name exactly. The final snapshot comes first (SPEC 6.2): if it
// fails the world is left untouched. Then the folder goes, the delete time
// is recorded, and last every other snapshot of the world, so only the
// final one stays, for 30 days (SPEC 6.6). Each step stops the rest when it
// fails, so the final snapshot is never lost. The record is written only
// once the folder is gone, so a live world never has one. The folder snapshots/<id>
// stays, so the id is never handed to another world (SPEC 5.2).
func (m *Manager) Delete(ctx context.Context, id, typedName, by string) error {
	unlock, err := m.Lock(id)
	if err != nil {
		return err
	}
	defer unlock()

	w, err := m.OpenWorld(id)
	if err != nil {
		return err
	}
	meta, err := readChangeable(w)
	_ = w.Close()
	if errors.Is(err, ErrNewerFormat) {
		return err
	}
	if err != nil {
		return ErrUnreadable
	}
	name := displayName(id, meta, nil)
	activeID, _, err := m.active.ActiveWorld(ctx)
	if err != nil {
		return err
	}
	if activeID == id {
		return ErrActive
	}
	if typedName != name {
		return ErrWrongName
	}

	final, err := m.AutoSnapshot(id, ReasonBeforeDelete, LabelBeforeDelete, by)
	if err != nil {
		return fmt.Errorf("take the final snapshot: %w", err)
	}
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	if err := m.removeWorld(id); err != nil {
		return err
	}
	// The world is gone already. Without a delete time the sweep times it
	// from when it first sees it, and the other snapshots stay until then.
	if err := m.recordDeleted(snaps, m.now()); err != nil {
		m.log.Warn("could not record when a world was deleted", "world", id, "error", err)
		return nil
	}
	// A snapshot left behind here is still listed under Deleted worlds and
	// goes with the rest at 30 days.
	if err := removeSnapshotsExcept(snaps, final.Name); err != nil {
		m.log.Warn("could not remove a deleted world's other snapshots", "world", id, "error", err)
	}
	return nil
}

// removeWorld renames the folder out of sight and removes it. A crash
// between the two leaves a .deleting-* folder that startup recovery clears.
func (m *Manager) removeWorld(id string) error {
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	return removeAside(worlds, id, PrefixDeleting+id+"-"+randomSuffix())
}

// DeletedWorld is a world whose folder is gone but whose snapshots remain.
type DeletedWorld struct {
	ID string
	// Name is the world's name in its newest snapshot, or the id when that
	// cannot be read.
	Name      string
	Snapshots []Snapshot
	// DeletedAt is when it was deleted, or when the sweep first saw it
	// deleted (SPEC 6.6); zero until then.
	DeletedAt time.Time
}

// Deleted lists the worlds that have snapshots but no folder, by name
// ignoring case (SPEC 6.6).
func (m *Manager) Deleted() ([]DeletedWorld, error) {
	all, err := openFolder(m.dirs.Snapshots)
	if err != nil {
		return nil, err
	}
	defer func() { _ = all.Close() }()
	entries, err := fs.ReadDir(all.FS(), ".")
	if err != nil {
		return nil, err
	}
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return nil, err
	}
	defer func() { _ = worlds.Close() }()
	var out []DeletedWorld
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		d, ok, err := m.readDeleted(worlds, e.Name())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b DeletedWorld) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// SnapshotWorldName returns the world's name as snapshot name recorded it,
// or the id when that cannot be read.
func (m *Manager) SnapshotWorldName(id, name string) string {
	snap, err := m.Snapshot(id, name)
	if err != nil {
		return id
	}
	return m.snapshotWorldName(id, snap)
}

func (m *Manager) snapshotWorldName(id string, snap Snapshot) string {
	meta, err := m.snapshotMeta(id, snap.Name)
	return displayName(id, meta, err)
}

// snapshotMeta reads the world.json a snapshot holds.
func (m *Manager) snapshotMeta(id, name string) (Meta, error) {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return Meta{}, err
	}
	defer func() { _ = snaps.Close() }()
	src, err := openDir(snaps, name)
	if err != nil {
		return Meta{}, err
	}
	defer func() { _ = src.Close() }()
	return ReadMeta(src)
}
