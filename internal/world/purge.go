package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/toddawhittaker/foreman/internal/telemetry"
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

// readDeleteTime reads when a deleted world was deleted. It writes
// nothing, so read paths never race a delete for good. A record that is
// missing or cannot be parsed gives zero: the world is not timed yet, and
// the sweep times it (StampDeleteTimes).
func readDeleteTime(snaps *os.Root) (time.Time, error) {
	b, err := snaps.ReadFile(DeletedFile)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var rec deletedRecord
	if json.Unmarshal(b, &rec) != nil {
		return time.Time{}, nil
	}
	return rec.DeletedAt, nil
}

// forgetDeleteRecord removes world id's delete time, as a restore does:
// a live world must never carry one, or losing its folder later would
// purge it at once.
func (m *Manager) forgetDeleteRecord(id string) {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			m.log.Warn("could not open the snapshots to remove a delete time", "world", id, "error", err)
		}
		return
	}
	defer func() { _ = snaps.Close() }()
	if err := snaps.Remove(DeletedFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.log.Warn("could not remove the delete time of a restored world", "world", id, "error", err)
	}
}

// StampDeleteTimes starts the 30 days of each deleted world that is not
// timed: deleted before Foreman kept the record, or whose record is
// unreadable or older than its newest snapshot. The clock starts now, so
// none is purged early (SPEC 6.6). Only the sweep calls it, and each world
// is stamped under its lock; a busy world waits for the next sweep.
func (m *Manager) StampDeleteTimes() error {
	list, err := m.Deleted()
	if err != nil {
		return err
	}
	for _, d := range list {
		if d.timed() {
			continue
		}
		if err := m.stampDeleteTime(d.ID); err != nil && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrNotDeleted) {
			m.log.Warn("could not record when a deleted world was deleted", "world", d.ID, "error", err)
		}
	}
	return nil
}

func (m *Manager) stampDeleteTime(id string) error {
	unlock, err := m.Lock(id)
	if err != nil {
		return err
	}
	defer unlock()
	d, err := m.deletedWorld(id)
	if err != nil || d.timed() {
		return err
	}
	now := m.now()
	// A clock behind the newest snapshot is wrong; wait until it is right.
	if now.Before(d.Snapshots[0].TakenAt) {
		return nil
	}
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	return m.recordDeleted(snaps, now)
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
func (m *Manager) DeleteForGood(id string, before func(DeletedWorld) error) (err error) {
	defer timeOp(telemetry.OpPurge)(&err)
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
	if d.DeletedAt, err = readDeleteTime(snaps); err != nil {
		// Without a delete time it is never purged, which is the safe side.
		m.log.Warn("could not read when a deleted world was deleted", "world", id, "error", err)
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

// timed reports whether the world has a delete time to count from. A time
// older than the newest snapshot is stale or from a clock that was behind,
// so it does not count: purging by it could remove a world early.
func (d DeletedWorld) timed() bool {
	if d.DeletedAt.IsZero() {
		return false
	}
	return len(d.Snapshots) == 0 || !d.DeletedAt.Before(d.Snapshots[0].TakenAt)
}

// PurgeAt is when the world's snapshots are removed for good, or zero when
// it is not timed yet.
func (d DeletedWorld) PurgeAt() time.Time {
	if !d.timed() {
		return time.Time{}
	}
	return d.DeletedAt.Add(PurgeAfter)
}

// PurgeDue reports whether the world's 30 days are up at now.
func (d DeletedWorld) PurgeDue(now time.Time) bool {
	at := d.PurgeAt()
	return !at.IsZero() && !now.Before(at)
}

// GoneForGood reports whether world id was deleted and has no snapshots
// left: its folder is gone and only the empty snapshots/<id> remains.
func (m *Manager) GoneForGood(id string) bool {
	if !ValidID(id) {
		return false
	}
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return false
	}
	defer func() { _ = worlds.Close() }()
	if _, err := worlds.Lstat(id); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return false
	}
	defer func() { _ = snaps.Close() }()
	list, err := m.listSnapshots(snaps)
	return err == nil && len(list) == 0
}
