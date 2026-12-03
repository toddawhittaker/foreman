package world

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
)

// leftoverPrefixes name work that a crash interrupted and that is safe to
// throw away: none of it was ever the real copy of anything. A mod change's
// set-aside zips (PrefixModUndo) are not among them: RecoverModUndo puts
// them back first.
var leftoverPrefixes = []string{PrefixPartial, PrefixStaging, PrefixDeleting}

// Recover runs once at startup, before anything else touches the worlds or
// snapshots folders, and clears what an interrupted operation left behind.
// Each step is its own function so a step that must finish work instead of
// discarding it can be added in order.
func (m *Manager) Recover(log *slog.Logger) error {
	if err := m.finishSwaps(log); err != nil {
		return err
	}
	RecoverModUndo(m.dirs.Worlds, log)
	// A world sits one level into the worlds folder and a snapshot's copy
	// of one two levels into the snapshots folder.
	for _, d := range []struct {
		dir   string
		depth int
	}{{m.dirs.Worlds, 1}, {m.dirs.Snapshots, 2}} {
		if err := removeLeftovers(d.dir, d.depth, log); err != nil {
			return err
		}
	}
	if err := narrowPasswords(m.dirs.Worlds, 1); err != nil {
		return err
	}
	return narrowPasswords(m.dirs.Snapshots, 2)
}

func narrowPasswords(dir string, depth int) error {
	root, err := openFolder(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return narrowFolders(root, dir, depth)
}

// narrowFolders narrows the RCON password file of every world folder depth
// levels below dir: worlds/<id> is 1, snapshots/<id>/<name> is 2. Copies
// made before copies kept 0640 may still be wider (SPEC 14.8). Symlinks
// are skipped, never followed, and so is a folder a newer Foreman wrote.
func narrowFolders(root *os.Root, dir string, depth int) error {
	if depth == 0 {
		// A world or snapshot a newer Foreman wrote is not changed (SPEC 5.1).
		if _, err := readChangeable(root); errors.Is(err, ErrNewerFormat) {
			return nil
		}
		if err := narrowRCONPassword(root); err != nil {
			return fmt.Errorf("narrow %s to 0640: %w", path.Join(dir, RCONPasswordFile), err)
		}
		return nil
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() { // a symlink's type is not a folder, so it is skipped
			continue
		}
		sub, err := root.OpenRoot(e.Name())
		if err != nil {
			return err
		}
		err = narrowFolders(sub, path.Join(dir, e.Name()), depth-1)
		_ = sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// removeLeftovers deletes every file or folder under dir whose name starts
// with a leftover prefix and that sits where Foreman puts its work in
// progress (leftoverPlace). Each world or snapshot copy is worldDepth
// levels below dir. A name deeper inside, such as a folder mod's own file,
// is the world's and is kept.
func removeLeftovers(dir string, worldDepth int, log *slog.Logger) error {
	root, err := openFolder(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var found []string
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if isLeftover(d.Name()) && leftoverPlace(p, worldDepth) {
			found = append(found, p)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// Nothing deeper can be Foreman's, so the walk stops there.
		if d.IsDir() && !leftoverPlace(p+"/x", worldDepth) {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("look for leftovers in %s: %w", dir, err)
	}
	for _, p := range found {
		if err := root.RemoveAll(p); err != nil {
			return fmt.Errorf("remove leftover %s: %w", path.Join(dir, p), err)
		}
		log.Info("removed leftover from an interrupted operation", "path", path.Join(dir, p))
	}
	return nil
}

// leftoverPlace reports whether p, a slash path worldDepth levels above a
// world folder's own, is where Foreman puts work in progress: anywhere
// above or in a world folder, and in its saves, mods and config folders.
// Below those, as inside a folder mod, a name is the world's own file
// whatever it starts with (SPEC 5.14, 6.1).
func leftoverPlace(p string, worldDepth int) bool {
	seg := strings.Split(p, "/")
	switch {
	case len(seg) <= worldDepth+1:
		return true
	case len(seg) == worldDepth+2:
		return slices.Contains([]string{SavesDir, ModsDir, ConfigDir}, seg[worldDepth])
	}
	return false
}

func isLeftover(name string) bool {
	for _, p := range leftoverPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// finishSwaps settles a restore that stopped between its renames (SPEC 6.5). If
// the world's folder is there and holds the swap's mark, the restored world
// was swapped in and the old one is removed. If it is there without the
// mark, it was made some other way after the swap began, and both are kept:
// only a person can tell which holds the world. If it is not there, the
// old one is put back; the staged replacement and any mark are leftovers
// the next step removes.
func (m *Manager) finishSwaps(log *slog.Logger) error {
	worlds, err := openFolder(m.dirs.Worlds)
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	entries, err := fs.ReadDir(worlds.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, ok := restoreOldID(e.Name())
		if !ok {
			continue
		}
		if err := m.settleSwap(worlds, e.Name(), id, log); err != nil {
			return err
		}
	}
	return nil
}

// settleSwap settles one restore that stopped mid-swap, whose live world
// was moved aside as old.
func (m *Manager) settleSwap(worlds *os.Root, old, id string, log *slog.Logger) error {
	_, err := worlds.Lstat(id)
	if errors.Is(err, fs.ErrNotExist) {
		if err := worlds.Rename(old, id); err != nil {
			return fmt.Errorf("put back world %s after an interrupted restore: %w", id, err)
		}
		log.Warn("reversed an interrupted restore; the world is as it was before", "world", id)
		return nil
	}
	if err != nil {
		return err
	}
	_, err = worlds.Lstat(path.Join(id, swapMark(old)))
	if errors.Is(err, fs.ErrNotExist) {
		log.Warn("kept a world's copy set aside by an interrupted restore, since the world's folder did not come from that restore; compare the two and remove the one not wanted",
			"world", id, "copy", path.Join(m.dirs.Worlds, old))
		return nil
	}
	if err != nil {
		return err
	}
	if err := worlds.RemoveAll(old); err != nil {
		return fmt.Errorf("remove the old copy of restored world %s: %w", id, err)
	}
	log.Info("finished an interrupted restore", "world", id)
	return nil
}

// restoreOldID reads the world id from a name swapIn made: the prefix, the
// id, a hyphen and a 16-character suffix.
func restoreOldID(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, PrefixRestoreOld)
	if !ok || len(rest) < 18 || rest[len(rest)-17] != '-' {
		return "", false
	}
	id := rest[:len(rest)-17]
	return id, ValidID(id)
}
