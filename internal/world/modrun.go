package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
)

// modRunFile sits in snapshots/<id>, beside the snapshot folders, so it is
// never part of a snapshot or of the world.
const modRunFile = "mod-run.json"

// modRun records an open run of mod changes on a stopped world (SPEC 9.4,
// ADR 0014): the snapshot taken before its first change, and the world's
// files as the last change left them. Drops are the mods the admin
// confirmed the game deletes from the save, which the next start honours
// (SPEC 7.4); the launch ends the run and with it the confirmation.
type modRun struct {
	Snapshot string          `json:"snapshot"`
	Files    []ManifestEntry `json:"files"`
	Drops    []string        `json:"drops,omitempty"`
}

// ModSnapshotHeld gives the snapshot a mod change needs (SPEC 9.4). On a
// stopped world whose run of mod changes is still open, it is the snapshot
// taken before the run's first change, and nothing new is taken. Otherwise
// it takes a new "Before mod change" snapshot. The caller holds Lock(id),
// has stopped the game, and must not change the mods if this fails.
func (m *Manager) ModSnapshotHeld(id, by string, running bool) (Snapshot, error) {
	if !running {
		if s, ok := m.ModRunSnapshot(id); ok {
			return s, nil
		}
	}
	m.endModRun(id)
	return m.AutoSnapshot(id, ReasonMods, LabelBeforeMods, by)
}

// ContinueModRunHeld records that a mod change on a stopped world worked,
// so the next one may reuse snap, with the drops its plan confirmed added to
// those of the run's earlier changes. A failure to record only costs the
// next change a fresh snapshot and the next start a confirmation, so it is
// logged.
func (m *Manager) ContinueModRunHeld(id string, snap Snapshot, drops []string) {
	if err := m.writeModRun(id, snap, drops); err != nil {
		m.log.Warn("could not record the run of mod changes", "world", id, "error", err)
		m.endModRun(id)
	}
}

func (m *Manager) writeModRun(id string, snap Snapshot, drops []string) error {
	w, err := m.OpenWorld(id)
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	files, err := modRunFiles(w)
	if err != nil {
		return err
	}
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	// The change just made moved the files, so the run it continues is
	// known by its snapshot alone.
	if old, ok := readModRun(snaps); ok && old.Snapshot == snap.Name {
		drops = slices.Concat(old.Drops, drops)
	}
	slices.Sort(drops)
	b, err := json.Marshal(modRun{Snapshot: snap.Name, Files: files, Drops: slices.Compact(drops)})
	if err != nil {
		return err
	}
	return WriteFileAtomic(snaps, modRunFile, b)
}

// ModRunSnapshot returns the snapshot that undoes every mod change of the
// world's open run, and whether a run is open (SPEC 9.4). Its TakenAt is
// the time before the first change, and its Files list the mod zips the
// world had then. Whenever Foreman cannot be sure the run still holds, it
// reports none: the marker is missing or unreadable, the snapshot is gone
// or not a mod snapshot, or the world's files changed since the last mod
// change (a game ran, a save was added, settings or a restore).
func (m *Manager) ModRunSnapshot(id string) (Snapshot, bool) {
	run, man, ok := m.openModRun(id, nil)
	if !ok {
		return Snapshot{}, false
	}
	return m.issued(id, Snapshot{Name: run.Snapshot, Manifest: man}), true
}

// confirmedDrops are the drops the world's open run of mod changes
// confirmed, none when no run holds (SPEC 7.4).
//
// A change to the player lists, such as a ban while the game is stopped,
// keeps the drops: it is not a change to the world's mods. It still ends the
// run, as the run's snapshot would undo it.
func (m *Manager) confirmedDrops(id string) []string {
	run, _, ok := m.openModRun(id, notPlayerList)
	if !ok {
		return nil
	}
	return run.Drops
}

// openModRun reads the world's open run of mod changes and its snapshot's
// manifest; ok is false whenever ModRunSnapshot would report none. Only the
// files keep says to keep are compared; nil keeps them all.
func (m *Manager) openModRun(id string, keep func(ManifestEntry) bool) (modRun, Manifest, bool) {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return modRun{}, Manifest{}, false
	}
	defer func() { _ = snaps.Close() }()
	run, ok := readModRun(snaps)
	if !ok {
		return modRun{}, Manifest{}, false
	}
	man, err := readManifest(snaps, run.Snapshot)
	if err != nil || man.Reason != ReasonMods {
		return modRun{}, Manifest{}, false
	}
	w, err := m.OpenWorld(id)
	if err != nil {
		return modRun{}, Manifest{}, false
	}
	defer func() { _ = w.Close() }()
	files, err := modRunFiles(w)
	if err != nil {
		return modRun{}, Manifest{}, false
	}
	was := run.Files
	if keep != nil {
		files = slices.DeleteFunc(files, func(e ManifestEntry) bool { return !keep(e) })
		was = slices.DeleteFunc(slices.Clone(was), func(e ManifestEntry) bool { return !keep(e) })
	}
	if !slices.EqualFunc(files, was, sameEntry) {
		return modRun{}, Manifest{}, false
	}
	return run, man, true
}

// notPlayerList is false for the server-side player lists.
func notPlayerList(e ManifestEntry) bool {
	switch e.Path {
	case path.Join(ConfigDir, ServerBanListFile), path.Join(ConfigDir, ServerAdminListFile), path.Join(ConfigDir, ServerWhiteListFile):
		return false
	}
	return true
}

// readModRun reads the run's marker as it stands, without checking it
// still holds.
func readModRun(snaps *os.Root) (modRun, bool) {
	b, err := snaps.ReadFile(modRunFile)
	if err != nil {
		return modRun{}, false
	}
	var run modRun
	if json.Unmarshal(b, &run) != nil || !ValidSnapshotName(run.Snapshot) {
		return modRun{}, false
	}
	run.Drops = slices.DeleteFunc(run.Drops, func(n string) bool { return !ValidModName(n) })
	return run, true
}

// modRunFiles lists the world's files as the run's marker compares them. It
// leaves out players.json: a read of the save writes it between two mod
// changes, and it is not a change to the world's mods, so it must not end
// the run or cost the next change a snapshot (SPEC 8.14, 9.4). It is still in
// the snapshot itself.
func modRunFiles(w *os.Root) ([]ManifestEntry, error) {
	files, err := worldFiles(w)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(files, func(e ManifestEntry) bool { return e.Path == PlayersFile }), nil
}

func sameEntry(a, b ManifestEntry) bool {
	return a.Path == b.Path && a.Size == b.Size && a.ModTime.Equal(b.ModTime)
}

// endModRun closes the world's run of mod changes. A marker left behind by
// a failure here still fails the files check once anything changes.
func (m *Manager) endModRun(id string) {
	snaps, err := m.openSnapshots(id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = snaps.Remove(modRunFile)
		_ = snaps.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.log.Warn("could not end the run of mod changes", "world", id, "error", err)
	}
}

// endingModRun runs swap, which puts a restored world in place, and ends
// the world's run of mod changes with it (SPEC 6.2, ADR 0014). The restored
// files can match the run's marker, as when the snapshot was taken during
// the run, so a run left open would let the next mod change reuse the
// snapshot from before the run, and its undo would also reverse the changes
// made before the restore. The marker is moved aside, durably, before swap
// and put back if swap fails, so a failed restore leaves the run as it was.
// A crash in between costs the next change only a fresh snapshot.
func (m *Manager) endingModRun(id string, swap func() error) error {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	aside := PrefixDeleting + modRunFile + "-" + randomSuffix()
	moved := true
	if err := snaps.Rename(modRunFile, aside); errors.Is(err, fs.ErrNotExist) {
		moved = false
	} else if err != nil {
		return fmt.Errorf("end the run of mod changes: %w", err)
	}
	if moved {
		if err := syncDir(snaps, "."); err != nil {
			_ = snaps.Rename(aside, modRunFile)
			return fmt.Errorf("end the run of mod changes: %w", err)
		}
	}
	if err := swap(); err != nil {
		if moved {
			if berr := snaps.Rename(aside, modRunFile); berr != nil {
				m.log.Warn("could not keep the run of mod changes after a failed restore", "world", id, "error", berr)
			}
		}
		return err
	}
	if moved {
		if err := snaps.Remove(aside); err != nil {
			m.log.Warn("could not remove the ended run of mod changes", "world", id, "error", err)
		}
	}
	return nil
}
