package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// DeletedFile records when a world was deleted. It lives in
// snapshots/<id>/ beside the snapshots it times (SPEC 5.10, 6.6), so it
// goes wherever they go.
const DeletedFile = "deleted.json"

// PurgeAfter is how long a deleted world's snapshots stay before they are
// removed for good (SPEC 6.6).
const PurgeAfter = 30 * 24 * time.Hour

// ErrNotDeleted is returned for a world that is not a deleted world with
// snapshots: it is live, or it has nothing left to remove.
var ErrNotDeleted = errors.New("there is no deleted world with that id")

// deletedRecord is DeletedFile.
type deletedRecord struct {
	DeletedAt time.Time `json:"deleted_at"`
}

// recordDeleted writes the delete time of world id.
func (m *Manager) recordDeleted(snaps *os.Root, at time.Time) error {
	b, err := json.Marshal(deletedRecord{DeletedAt: at.UTC()})
	if err != nil {
		return err
	}
	return WriteFileAtomic(snaps, DeletedFile, append(b, '\n'))
}

// deletedAt reads when a deleted world was deleted. A world deleted before
// Foreman kept this record, or whose record cannot be read, starts its
// clock now, the first time it is seen, so it gets the full 30 days and is
// never purged early (SPEC 6.6).
func (m *Manager) deletedAt(snaps *os.Root) (time.Time, error) {
	b, err := snaps.ReadFile(DeletedFile)
	if err == nil {
		var rec deletedRecord
		if json.Unmarshal(b, &rec) == nil && !rec.DeletedAt.IsZero() {
			return rec.DeletedAt, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, err
	}
	now := m.now().UTC()
	if err := m.recordDeleted(snaps, now); err != nil {
		return time.Time{}, err
	}
	return now, nil
}

// removeSnapshotsExcept removes every snapshot folder in snaps but keep,
// damaged ones included, stopping at the first failure.
func removeSnapshotsExcept(snaps *os.Root, keep string) error {
	entries, err := fs.ReadDir(snaps.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || !ValidSnapshotName(e.Name()) || e.Name() == keep {
			continue
		}
		if err := removeAside(snaps, e.Name(), PrefixDeleting+randomSuffix()); err != nil {
			return fmt.Errorf("remove snapshot %s: %w", e.Name(), err)
		}
	}
	return nil
}

// DeleteForGood removes every snapshot of a deleted world, so it leaves
// Deleted worlds (SPEC 5.10, 6.6). The folder snapshots/<id> stays, so the
// id is never handed to another world (SPEC 5.2). before runs once the
// world is held and known to be deleted, so the caller can check it and
// record the removal; its error stops it. A failure partway leaves the
// rest of the snapshots listed.
func (m *Manager) DeleteForGood(id string, before func(DeletedWorld) error) error {
	if !ValidID(id) {
		return ErrNotDeleted
	}
	unlock, err := m.Lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	d, err := m.deletedWorld(id)
	if err != nil {
		return err
	}
	if err := before(d); err != nil {
		return err
	}
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	if err := removeSnapshotsExcept(snaps, ""); err != nil {
		return err
	}
	m.forgetDeleteTime(snaps, id)
	return nil
}

// forgetDeleteTime removes a deleted world's delete time once its last
// snapshot is gone, so nothing about it is left but the empty folder that
// keeps its id taken (SPEC 5.2). A live world has none to remove.
func (m *Manager) forgetDeleteTime(snaps *os.Root, id string) {
	entries, err := fs.ReadDir(snaps.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && ValidSnapshotName(e.Name()) {
			return
		}
	}
	if err := snaps.Remove(DeletedFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.log.Warn("remove the delete time of a world with no snapshots left", "world", id, "error", err)
	}
}

// deletedWorld is one deleted world as Deleted lists it, or ErrNotDeleted.
func (m *Manager) deletedWorld(id string) (DeletedWorld, error) {
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return DeletedWorld{}, err
	}
	defer func() { _ = worlds.Close() }()
	d, ok, err := m.readDeleted(worlds, id)
	if err != nil {
		return DeletedWorld{}, err
	}
	if !ok {
		return DeletedWorld{}, ErrNotDeleted
	}
	return d, nil
}

// readDeleted reads world id as a deleted world. ok is false when its
// folder is there or it has no snapshots left.
func (m *Manager) readDeleted(worlds *os.Root, id string) (d DeletedWorld, ok bool, err error) {
	if _, err := worlds.Lstat(id); err == nil {
		return DeletedWorld{}, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return DeletedWorld{}, false, err
	}
	snaps, err := m.openSnapshots(id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return DeletedWorld{}, false, nil
	}
	if err != nil {
		return DeletedWorld{}, false, err
	}
	defer func() { _ = snaps.Close() }()
	list, err := m.listSnapshots(snaps)
	if err != nil || len(list) == 0 {
		return DeletedWorld{}, false, err
	}
	d = DeletedWorld{ID: id, Name: m.snapshotWorldName(id, list[0]), Snapshots: list}
	if d.DeletedAt, err = m.deletedAt(snaps); err != nil {
		// Without a delete time it is never purged, which is the safe side.
		m.log.Warn("could not record when a deleted world was deleted", "world", id, "error", err)
	}
	return d, true, nil
}

// DuePurges lists the deleted worlds whose 30 days are up at now (SPEC 6.6).
func (m *Manager) DuePurges(now time.Time) ([]DeletedWorld, error) {
	list, err := m.Deleted()
	if err != nil {
		return nil, err
	}
	var due []DeletedWorld
	for _, d := range list {
		if d.PurgeDue(now) {
			due = append(due, d)
		}
	}
	return due, nil
}

// PurgeAt is when the world's snapshots are removed for good, or zero when
// its delete time could not be recorded.
func (d DeletedWorld) PurgeAt() time.Time {
	if d.DeletedAt.IsZero() {
		return time.Time{}
	}
	return d.DeletedAt.Add(PurgeAfter)
}

// PurgeDue reports whether the world's 30 days are up at now.
func (d DeletedWorld) PurgeDue(now time.Time) bool {
	at := d.PurgeAt()
	return !at.IsZero() && !now.Before(at)
}
