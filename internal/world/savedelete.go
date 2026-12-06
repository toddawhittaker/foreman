package world

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// ReasonSaveDelete is the reason of the snapshot taken before a save is
// deleted (SPEC 5.11, 6.2).
const ReasonSaveDelete Reason = "save-delete"

// LabelBeforeSaveDelete labels that snapshot.
const LabelBeforeSaveDelete = "Before save delete"

// Refusals of a save delete (SPEC 5.11).
var (
	// ErrSaveInUse is the save the running game loaded.
	ErrSaveInUse = errors.New("the running game loaded this save, so it cannot be deleted. Stop the game first")
	// ErrSaveLoadUnknown is a running game whose loaded save Foreman cannot
	// tell, so any save may be the one.
	ErrSaveLoadUnknown = errors.New("Foreman cannot tell which save the running game loaded. Stop the game first") //nolint:staticcheck // starts with the product's name
	// ErrSaveWriting is a save the game is still writing.
	ErrSaveWriting = errors.New("the game is still writing this save, so it cannot be deleted")
	// ErrSaveChanged is a save the game wrote again after the snapshot, so
	// the snapshot does not hold what would be deleted.
	ErrSaveChanged = errors.New("the game wrote this save again while it was being deleted, so it was kept. Try again")
)

// RunningSave says whether the world's game is running and, if so, which
// save it loaded; loaded is "" when that is not known.
type RunningSave func() (loaded string, running bool)

// DeleteSave removes one save from a world's saves folder (SPEC 5.11). It
// holds the world, refuses a save still being written and the save the
// running game loaded, takes the automatic snapshot SPEC 6.2 requires,
// checks the save is still what the snapshot holds, calls audit, and only
// then removes the file. A failure before the
// removal leaves the save where it was. name is only ever a file name in
// the world's saves folder.
func (m *Manager) DeleteSave(id, name, by string, running RunningSave, audit func() error) (Snapshot, error) {
	if strings.HasSuffix(name, tempSaveSuffix) && plainSaveName(name) {
		return Snapshot{}, ErrSaveWriting
	}
	if !ValidSaveName(name) {
		return Snapshot{}, ErrSaveNotFound
	}
	unlock, err := m.Lock(id)
	if err != nil {
		return Snapshot{}, err
	}
	defer unlock()
	root, err := m.OpenWorld(id)
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = root.Close() }()
	if _, err := readChangeable(root); err != nil {
		return Snapshot{}, err
	}
	file := path.Join(SavesDir, name)
	info, err := root.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return Snapshot{}, ErrSaveNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	if loaded, on := running(); on {
		switch loaded {
		case "":
			return Snapshot{}, ErrSaveLoadUnknown
		case name:
			return Snapshot{}, ErrSaveInUse
		}
	}
	snap, err := m.AutoSnapshot(id, ReasonSaveDelete, LabelBeforeSaveDelete, by)
	if err != nil {
		return Snapshot{}, err
	}
	if m.afterSaveDeleteSnapshot != nil {
		m.afterSaveDeleteSnapshot()
	}
	// The game runs outside the world lock and may have written the save
	// again since the snapshot; deleting it then would lose what no
	// snapshot holds (SPEC 6.2). The early look saves the work below; the
	// last one comes right before the audit entry and the remove.
	if err := sameAsSnapshot(root, file, snap); err != nil {
		return Snapshot{}, err
	}
	if err := m.checkSnapshotFirst(id, snap); err != nil {
		return Snapshot{}, err
	}
	if err := m.changeableNow(root); err != nil {
		return Snapshot{}, err
	}
	if m.beforeSaveDeleteLastCheck != nil {
		m.beforeSaveDeleteLastCheck()
	}
	if err := sameAsSnapshot(root, file, snap); err != nil {
		return Snapshot{}, err
	}
	// Audit first: a failed entry keeps the file (SPEC 12.9).
	if err := audit(); err != nil {
		return Snapshot{}, err
	}
	if err := root.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, err
	}
	return snap, nil
}

// sameAsSnapshot returns ErrSaveChanged unless the file in the world has
// the size and modification time the snapshot recorded for it.
func sameAsSnapshot(root *os.Root, file string, snap Snapshot) error {
	i := slices.IndexFunc(snap.Files, func(f ManifestEntry) bool { return f.Path == file })
	if i < 0 {
		return ErrSaveChanged
	}
	info, err := root.Lstat(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrSaveChanged
		}
		return err
	}
	if rec := snap.Files[i]; info.Size() != rec.Size || !info.ModTime().Equal(rec.ModTime) {
		return ErrSaveChanged
	}
	return nil
}
