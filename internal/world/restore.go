package world

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

// PrefixRestoreOld names a live world moved aside during a restore's swap
// (SPEC 6.5). Startup recovery finishes or reverses the swap.
const PrefixRestoreOld = ".restore-old-"

// ErrRestoreInterrupted is returned when restoring a world while a copy an
// earlier restore set aside is still beside it: with the world's folder
// gone, the world was not deleted and startup recovery puts the copy back;
// with the folder there, the live world is already the restored one and
// recovery removes the copy. A restart finishes the earlier restore in both
// cases (SPEC 6.5).
var ErrRestoreInterrupted = errors.New("an earlier restore of this world did not finish. Restart Foreman so it can finish it, then try again")

// ErrRestoreNameTaken is returned when restoring a deleted world whose name
// another world now has (SPEC 5.2).
var ErrRestoreNameTaken = errors.New("another world now has this world's name. Rename that world, then restore this snapshot")

// Restore puts a world back exactly as snapshot name recorded it, file
// contents and modification times both (SPEC 6.5, 6.9). It returns the
// "Before restore" snapshot, which is the undo. When the restore fails
// after that snapshot was taken, it is still returned with the error, so
// the admin can be told an undo exists.
//
// The restored world is built beside the live one first, then swapped in
// by two renames, so the path worlds/<id> only ever holds a whole world.
// Once the swap is done the restore has worked; cleanup that fails after
// it is logged, not returned.
//
// When the world's folder is gone (a deleted world) there is nothing to
// snapshot, so the returned snapshot is empty. The world is recreated and
// becomes active only if no world is. A world whose live world.json cannot
// be read is refused: nothing shows it is safe to change (SPEC 5.1).
func (m *Manager) Restore(ctx context.Context, id, name, by string) (Snapshot, error) {
	unlock, err := m.Lock(id)
	if err != nil {
		return Snapshot{}, err
	}
	defer unlock()
	return m.RestoreHeld(ctx, id, name, by)
}

// RestoreHeld is Restore for a caller that already holds Lock(id), such as
// server control restoring a running world: it stops the game, restores and
// starts it again under one lock (SPEC 6.5).
func (m *Manager) RestoreHeld(ctx context.Context, id, name, by string) (Snapshot, error) {
	snap, err := m.Snapshot(id, name)
	if err != nil {
		return Snapshot{}, err
	}
	live, err := m.OpenWorld(id)
	if errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, m.restoreDeleted(ctx, id, snap)
	}
	if err != nil {
		return Snapshot{}, err
	}
	liveMeta, err := readChangeable(live)
	_ = live.Close()
	if err != nil {
		return Snapshot{}, err
	}
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = worlds.Close() }()
	// A copy an earlier restore set aside and could not remove stays until
	// startup recovery does; a second swap beside it would leave two copies
	// for recovery to tell apart.
	if aside, err := setAside(worlds, id); err != nil {
		return Snapshot{}, err
	} else if aside {
		return Snapshot{}, ErrRestoreInterrupted
	}
	release, err := m.checkRestore(ctx, id, snap)
	if err != nil {
		return Snapshot{}, err
	}
	defer release()

	// The automatic snapshot comes first: staging sets times on zips that
	// share an inode with the live world (SPEC 6.2, 6.9).
	before, err := m.snapshot(id, ReasonBeforeRestore, LabelBeforeRestore, by, false)
	if err != nil {
		return Snapshot{}, fmt.Errorf("take the snapshot before restoring: %w", err)
	}
	staging := PrefixStaging + id + "-" + randomSuffix()
	if err := m.stage(worlds, staging, id, snap); err != nil {
		_ = worlds.RemoveAll(staging)
		return before, err
	}
	if err := keepArchived(worlds, staging, liveMeta.Archived); err != nil {
		_ = worlds.RemoveAll(staging)
		return before, err
	}
	old := PrefixRestoreOld + id + "-" + randomSuffix()
	if err := WriteFileAtomic(worlds, path.Join(staging, swapMark(old)), nil); err != nil {
		_ = worlds.RemoveAll(staging)
		return before, err
	}
	err = m.commitStaged(ctx, worlds, staging, id, snap, func() error {
		return m.endingModRun(id, func() error { return swapIn(worlds, staging, id, old, m.midSwap) })
	})
	if err != nil {
		// The staged copy is never the live world, so a failure before or
		// in the swap leaves nothing that needs it.
		_ = worlds.RemoveAll(staging)
		return before, err
	}
	m.forgetDeleteRecord(id)
	if err := syncDir(worlds, "."); err != nil {
		m.log.Warn("restore: could not sync the worlds folder", "world", id, "error", err)
	}
	// Startup recovery removes the old copy if this fails; the mark stays
	// so it knows the copy may go.
	if err := worlds.RemoveAll(old); err != nil {
		m.log.Warn("restore: could not remove the replaced world", "world", id, "error", err)
	} else if err := worlds.Remove(path.Join(id, swapMark(old))); err != nil {
		m.log.Warn("restore: could not remove the swap's mark", "world", id, "error", err)
	}
	// Retention runs last, so it can never remove the snapshot being
	// restored while its files are still needed.
	m.pruneOrWarn(id)
	return before, nil
}

// checkRestore runs every check a restore needs before it writes anything:
// the snapshot's world.json is not newer than this Foreman and its name is
// not another world's (SPEC 5.2), there is room for the copies (SPEC 6.11), and the
// snapshot's files match its manifest (SPEC 6.7). It takes no lock, so it never
// holds up other worlds; commitStaged checks the name again at the swap. On
// success the space stays reserved until release is called.
func (m *Manager) checkRestore(ctx context.Context, id string, snap Snapshot) (release func(), err error) {
	if err := m.checkRestoreName(ctx, id, snap); err != nil {
		return nil, err
	}
	release, err = Reserve(m.dirs.Worlds, copyBytes(snap.Files))
	if err != nil {
		return nil, err
	}
	if err := m.checkFiles(id, snap); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// CheckSnapshotFormat refuses, with ErrNewerFormat, a snapshot whose
// world.json a newer Foreman wrote, which no restore may put back (SPEC 5.1).
// A caller checks it before it stops a game for a restore, so the refusal
// kicks no one. A snapshot whose world.json cannot be read is refused with
// the read's error: the check cannot tell it is safe to put back, and a
// refusal found only after the stop would kick everyone for nothing.
func (m *Manager) CheckSnapshotFormat(id, name string) error {
	_, err := m.restorableMeta(id, name)
	return err
}

// restorableMeta is the snapshot's world.json when a restore may put it
// back, and CheckSnapshotFormat's refusal when not.
func (m *Manager) restorableMeta(id, name string) (Meta, error) {
	meta, err := m.snapshotMeta(id, name)
	if err != nil {
		return Meta{}, err
	}
	if meta.Newer() {
		return Meta{}, ErrNewerFormat
	}
	return meta, nil
}

// checkRestoreName refuses, as CheckSnapshotFormat does, a snapshot whose
// world.json cannot be read or a newer Foreman wrote, and one whose world
// name another world now has (SPEC 5.1, 5.2). The name's shape is not
// checked: a restore puts back a name the world already had, even one an
// older Foreman let through.
func (m *Manager) checkRestoreName(ctx context.Context, id string, snap Snapshot) error {
	meta, err := m.restorableMeta(id, snap.Name)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		return nil
	}
	if err := m.nameFree(ctx, id, name); errors.Is(err, ErrNameTaken) {
		return ErrRestoreNameTaken
	} else if err != nil {
		return err
	}
	return nil
}

// commitStaged runs swap, which puts the staged world in place. The name is
// checked again first, with createMu held until swap is done, so no world
// made or renamed meanwhile can take the restored name (SPEC 5.2). The lock is
// held only for this step, not for the copying before it. A refused name
// removes the staged world.
func (m *Manager) commitStaged(ctx context.Context, worlds *os.Root, staging, id string, snap Snapshot, swap func() error) error {
	if m.afterStage != nil {
		m.afterStage()
	}
	m.createMu.Lock()
	defer m.createMu.Unlock()
	if err := m.checkRestoreName(ctx, id, snap); err != nil {
		_ = worlds.RemoveAll(staging)
		return err
	}
	return swap()
}

// restoreDeleted recreates a deleted world from a snapshot. The checks come
// first and nothing is written until they pass. A folder that is gone while
// a copy an unfinished restore set aside is beside it is not a deleted
// world, so it is refused: recreating it would let recovery remove the copy.
func (m *Manager) restoreDeleted(ctx context.Context, id string, snap Snapshot) error {
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	if aside, err := setAside(worlds, id); err != nil {
		return err
	} else if aside {
		return ErrRestoreInterrupted
	}
	release, err := m.checkRestore(ctx, id, snap)
	if err != nil {
		return err
	}
	defer release()
	staging := PrefixStaging + id + "-" + randomSuffix()
	if err := m.stage(worlds, staging, id, snap); err != nil {
		_ = worlds.RemoveAll(staging)
		return err
	}
	// A deleted world has no current state to keep; it comes back unarchived,
	// so it can never become active while archived.
	if err := keepArchived(worlds, staging, false); err != nil {
		_ = worlds.RemoveAll(staging)
		return err
	}
	err = m.commitStaged(ctx, worlds, staging, id, snap, func() error {
		return m.endingModRun(id, func() error { return worlds.Rename(staging, id) })
	})
	if err != nil {
		_ = worlds.RemoveAll(staging)
		return err
	}
	m.forgetDeleteRecord(id)
	m.finishCommitted(ctx, worlds, id)
	return nil
}

// checkFiles refuses a snapshot whose files no longer match its manifest,
// before anything is written.
func (m *Manager) checkFiles(id string, snap Snapshot) error {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	src, err := openDir(snaps, snap.Name)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	for _, f := range snap.Files {
		if !fs.ValidPath(f.Path) || f.Path == "." || f.Path == ManifestFile {
			return &DamagedError{Kind: DamageBadPath, Path: f.Path}
		}
		info, err := src.Lstat(f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return &DamagedError{Kind: DamageMissing, Path: f.Path}
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != f.Size {
			return &DamagedError{Kind: DamageChanged, Path: f.Path}
		}
		// Older snapshots have no hash, so there is nothing to check (SPEC 6.7).
		if f.SHA256 == "" {
			continue
		}
		sum, err := hashFile(src, f.Path)
		if err != nil {
			return err
		}
		if sum != f.SHA256 {
			return &DamagedError{Kind: DamageChangedSince, Path: f.Path}
		}
	}
	return nil
}

// stage builds the restored world in dir from the snapshot's files and sets
// every file's modification time from the manifest.
func (m *Manager) stage(worlds *os.Root, dir, id string, snap Snapshot) error {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return err
	}
	defer func() { _ = snaps.Close() }()
	src, err := openDir(snaps, snap.Name)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	if err := Mkdir(worlds, dir); err != nil {
		return err
	}
	dst, err := worlds.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	for _, sub := range []string{SavesDir, ModsDir, ConfigDir} {
		if err := Mkdir(dst, sub); err != nil {
			return err
		}
	}
	for _, f := range snap.Files {
		if _, err := placeFile(src, dst, f); err != nil {
			return fmt.Errorf("restore %s: %w", f.Path, err)
		}
		// The time goes on after placing: a hard-linked zip shares its time
		// with every other link, so the manifest is the record (SPEC 6.9).
		if err := dst.Chtimes(f.Path, f.ModTime, f.ModTime); err != nil {
			return err
		}
	}
	return syncDir(dst, ".")
}

// keepArchived makes the staged world's archive flag archived, whatever the
// snapshot's world.json says (SPEC 5.9, 6.5). A world.json that already
// matches is left as the snapshot recorded it, time and all.
func keepArchived(worlds *os.Root, staging string, archived bool) error {
	dst, err := worlds.OpenRoot(staging)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()
	meta, err := ReadMeta(dst)
	if err != nil || meta.Archived == archived {
		return nil //nolint:nilerr // a world.json that cannot be read is restored as it was
	}
	meta.Archived = archived
	return WriteMeta(dst, meta)
}

// setAside reports whether the worlds folder holds a copy of world id that
// a restore's swap set aside.
func setAside(worlds *os.Root, id string) (bool, error) {
	entries, err := fs.ReadDir(worlds.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if got, ok := restoreOldID(e.Name()); ok && got == id {
			return true, nil
		}
	}
	return false, nil
}

// swapMark names the empty file a restore puts in its staged world to
// record that the world moved aside as old is the one it replaces. Startup
// recovery removes old only when the world's folder holds it, so a folder
// made again some other way never costs the copy (SPEC 6.5). It is a
// leftover, so no snapshot keeps it and recovery removes it.
func swapMark(old string) string { return PrefixDeleting + old }

// swapIn moves the live world aside as old and renames the staged one into
// its place; the caller removes old. mid, when not nil, runs between the
// two renames, and its error fails the swap there. On failure the live
// world is put back and the staged one removed.
func swapIn(worlds *os.Root, staging, id, old string, mid func() error) error {
	if err := worlds.Rename(id, old); err != nil {
		_ = worlds.RemoveAll(staging)
		return err
	}
	var err error
	if mid != nil {
		err = mid()
	}
	if err == nil {
		err = worlds.Rename(staging, id)
	}
	if err != nil {
		// Put the live world back; recovery does the same after a crash.
		if berr := worlds.Rename(old, id); berr != nil {
			return fmt.Errorf("swap in the restored world: %w; put the old one back: %w", err, berr)
		}
		_ = worlds.RemoveAll(staging)
		return err
	}
	return nil
}
