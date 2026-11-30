package world

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

// The reads below are how server control and the web layer look into a
// world's folder: each opens the folder as a root, so a link that leads out
// of the world is refused (SPEC 14.5), and closes it again. No caller
// outside this package opens a world's folder itself.

// ErrWorldGone is wrapped by a read when the world's folder itself is
// missing, as against a file in it: a caller that treats a missing file as
// "nothing there" must not do so for a missing world (SPEC 14.8). The error
// also wraps fs.ErrNotExist, so a caller that does not tell the two apart
// is unchanged.
var ErrWorldGone = errors.New("the world's folder is gone")

// withWorld opens the world's folder as a root for read and closes it after.
// A missing folder is ErrWorldGone, and any other fault opening it comes as
// it is.
func (m *Manager) withWorld(id string, read func(root *os.Root) error) error {
	root, err := m.OpenWorld(id)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrWorldGone, err)
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return read(root)
}

// FolderThere reports whether the world's folder is there: nil when it is,
// an error wrapping fs.ErrNotExist when it is gone, and any other fault as
// it is.
func (m *Manager) FolderThere(id string) error {
	return m.withWorld(id, func(*os.Root) error { return nil })
}

// Meta reads the world's world.json.
func (m *Manager) Meta(id string) (Meta, error) {
	var meta Meta
	err := m.withWorld(id, func(root *os.Root) (err error) {
		meta, err = ReadMeta(root)
		return err
	})
	return meta, err
}

// Lstat describes the file name, a slash path inside the world's folder,
// without following a link in its place.
func (m *Manager) Lstat(id, name string) (fs.FileInfo, error) {
	var info fs.FileInfo
	err := m.withWorld(id, func(root *os.Root) (err error) {
		info, err = root.Lstat(name)
		return err
	})
	return info, err
}

// ReadFile reads the regular file name, a slash path inside the world's
// folder, refusing one larger than limit (ReadSmallFile).
func (m *Manager) ReadFile(id, name string, limit int64) ([]byte, error) {
	var b []byte
	err := m.withWorld(id, func(root *os.Root) (err error) {
		b, err = ReadSmallFile(root, name, limit)
		return err
	})
	return b, err
}

// OpenFile opens the regular file name, a slash path inside the world's
// folder, for read. The caller closes it.
func (m *Manager) OpenFile(id, name string) (*os.File, fs.FileInfo, error) {
	var (
		f    *os.File
		info fs.FileInfo
	)
	err := m.withWorld(id, func(root *os.Root) (err error) {
		f, info, err = openRegular(root, name)
		return err
	})
	return f, info, err
}

// HasModList reports whether the world has a mods/mod-list.json; a missing
// world is an error.
func (m *Manager) HasModList(id string) (bool, error) {
	var has bool
	err := m.withWorld(id, func(root *os.Root) error {
		_, err := root.Lstat(path.Join(ModsDir, ModListFile))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		has = err == nil
		return err
	})
	return has, err
}

// ModListStates is ModListStates of the world's mods folder.
func (m *Manager) ModListStates(id string) (map[string]bool, error) {
	var states map[string]bool
	err := m.withWorld(id, func(root *os.Root) (err error) {
		states, err = ModListStates(root)
		return err
	})
	return states, err
}

// CreateSaveTemp creates a temp file in the world's saves folder for an
// upload, named relative to the world's folder as AddSave takes it. The
// caller closes it; AddSave or RemoveSaveTemp removes it.
func (m *Manager) CreateSaveTemp(id string) (f *os.File, temp string, err error) {
	err = m.withWorld(id, func(root *os.Root) error {
		f, temp, err = CreateTemp(root, SavesDir)
		return err
	})
	return f, temp, err
}

// RemoveSaveTemp removes a temp file CreateSaveTemp made, for an upload
// that failed before AddSave.
func (m *Manager) RemoveSaveTemp(id, temp string) error {
	if path.Dir(temp) != SavesDir || !strings.HasPrefix(path.Base(temp), PrefixPartial) {
		return fs.ErrNotExist
	}
	return m.withWorld(id, func(root *os.Root) error { return root.Remove(temp) })
}

// ModFolder is a mods folder as an undo compares it (SPEC 9.4): the newest
// zip version of each mod, which mods mod-list.json turns on or off, and the
// mod-settings.dat bytes.
type ModFolder struct {
	// Zips is each mod's newest zip version, by name.
	Zips map[string]string
	// Listed is name to enabled; nil when there is no mod-list.json.
	Listed map[string]bool
	// Settings is the mod-settings.dat; HasSettings is false when there is
	// none.
	Settings    []byte
	HasSettings bool
}

// maxModFolderFile caps what is read of mod-list.json and mod-settings.dat.
const maxModFolderFile = 8 << 20

// WorldModFolder reads the world's mods folder without changing it.
func (m *Manager) WorldModFolder(id string) (ModFolder, error) {
	var f ModFolder
	err := m.withWorld(id, func(root *os.Root) (err error) {
		f, err = readModFolder(root)
		return err
	})
	return f, err
}

// SnapshotModFolder reads the mods folder of the world's snapshot name.
func (m *Manager) SnapshotModFolder(id, name string) (ModFolder, error) {
	snaps, err := m.openSnapshots(id, false)
	if err != nil {
		return ModFolder{}, err
	}
	defer func() { _ = snaps.Close() }()
	root, err := openDir(snaps, name)
	if err != nil {
		return ModFolder{}, err
	}
	defer func() { _ = root.Close() }()
	return readModFolder(root)
}

func readModFolder(root *os.Root) (ModFolder, error) {
	f := ModFolder{Zips: map[string]string{}}
	files, err := NewestZips(root)
	if err != nil {
		return f, err
	}
	for name, file := range files {
		_, f.Zips[name], _ = SplitModFile(strings.TrimSuffix(file, ".zip"))
	}
	if f.Listed, err = ModListStates(root); err != nil {
		return f, err
	}
	f.Settings, err = ReadSmallFile(root, path.Join(ModsDir, ModSettingsFile), maxModFolderFile)
	switch {
	case err == nil:
		f.HasSettings = true
	case !errors.Is(err, fs.ErrNotExist):
		return f, err
	}
	return f, nil
}
