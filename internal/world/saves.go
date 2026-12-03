package world

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Save is one save zip in a world's saves folder (SPEC 5.11).
type Save struct {
	Name    string
	Size    int64
	ModTime time.Time
}

// SaveList is what the saves page shows for one world.
type SaveList struct {
	WorldName string
	// LoadSave is the save chosen to load, or empty for the newest
	// (SPEC 7.11).
	LoadSave string
	// Newer is true when a newer Foreman wrote world.json, so saves can be
	// downloaded but nothing can be changed.
	Newer bool
	// Saves are newest first.
	Saves []Save
}

// Refusals the saves page shows in words.
var (
	ErrSaveName     = errors.New("a save's name must end in .zip, must not start with a dot, and must not contain a slash")
	ErrSaveExists   = errors.New("this world already has a save with that name. Rename the file and upload it again")
	ErrSaveNotFound = errors.New("this world has no save with that name")
	// ErrWorldChanged's text is the wording shown to the user as it is.
	ErrWorldChanged = errors.New("This world was changed or deleted while your upload was running. Nothing was saved; upload it again.") //nolint:staticcheck // shown to the user as written
)

// AddSaveWait is how long AddSave waits for a busy world before giving up.
const AddSaveWait = 60 * time.Second

// maxSaveNameLength is the longest file name most filesystems allow.
const maxSaveNameLength = 255

// ValidSaveName reports whether name is a save Foreman will take, list,
// load or import: a plain file name of a save (see plainSaveName) that is not
// one of the game's partial saves, which end in .tmp.zip (SPEC 5.11).
func ValidSaveName(name string) bool {
	return plainSaveName(name) && !strings.HasSuffix(name, tempSaveSuffix)
}

// plainSaveName reports whether name is a plain file name of a save: a base
// name that ends in .zip and does not start with a dot. Download uses this
// one, so an admin can still fetch a partial save to look at it.
func plainSaveName(name string) bool {
	if name == "" || len(name) > maxSaveNameLength || !strings.HasSuffix(name, ".zip") || name[0] == '.' {
		return false
	}
	if strings.ContainsAny(name, `/\`) || path.Base(name) != name {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// tempSaveSuffix ends the name the game gives a save while it writes it; a
// killed save leaves the file behind.
const tempSaveSuffix = ".tmp.zip"

// listSaves returns the saves in a world's root, newest first, with equal
// times in name order. Anything else in the folder, such as a partial
// upload or the game's unfinished save, is not a save.
func listSaves(root *os.Root) ([]Save, error) {
	entries, err := fs.ReadDir(root.FS(), SavesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Save
	for _, e := range entries {
		if !e.Type().IsRegular() || !ValidSaveName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, Save{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	slices.SortFunc(out, func(a, b Save) int {
		return cmp.Or(b.ModTime.Compare(a.ModTime), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// newestSave is the single decision of which save the game will load: the
// one with the newest modification time (SPEC 7.11).
func newestSave(root *os.Root) (Save, bool, error) {
	saves, err := listSaves(root)
	if err != nil || len(saves) == 0 {
		return Save{}, false, err
	}
	return saves[0], true, nil
}

// NewestSave returns the world's newest save, the one the game loads. The
// pre-start check must use it (SPEC 7.4, 7.11). found is false when the
// world has no saves.
func (m *Manager) NewestSave(id string) (save Save, found bool, err error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return Save{}, false, err
	}
	defer func() { _ = root.Close() }()
	return newestSave(root)
}

// Saves lists a world's saves with the choice of which loads (SPEC 5.11).
// A world whose world.json cannot be read still lists its saves, under its
// id.
func (m *Manager) Saves(id string) (SaveList, error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return SaveList{}, err
	}
	defer func() { _ = root.Close() }()

	meta, err := ReadMeta(root)
	out := SaveList{WorldName: displayName(id, meta, err)}
	if err == nil {
		out.LoadSave = meta.LoadSave
		out.Newer = meta.Newer()
	}
	out.Saves, err = listSaves(root)
	return out, err
}

// LoadChoice is the name of the save chosen to load at the next start, or
// "" when none is chosen (SPEC 7.11). It reads only world.json, so a page
// that redraws often does not list the saves folder.
func (m *Manager) LoadChoice(id string) string {
	root, err := m.OpenWorld(id)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	meta, err := ReadMeta(root)
	if err != nil {
		return ""
	}
	return meta.LoadSave
}

// OpenSave opens a save for download. The caller closes the file.
func (m *Manager) OpenSave(id, name string) (*os.File, fs.FileInfo, error) {
	if !plainSaveName(name) {
		return nil, nil, ErrSaveNotFound
	}
	root, err := m.OpenWorld(id)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = root.Close() }()
	// Lstat first: a symlink, even one that stays inside the world, could
	// serve another file such as the RCON password (SPEC 14.8).
	p := path.Join(SavesDir, name)
	linfo, err := root.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !linfo.Mode().IsRegular()) {
		return nil, nil, ErrSaveNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	// Non-blocking so a pipe swapped in after the Lstat cannot hang the open;
	// reads of the regular file that SameFile confirms never block.
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrSaveNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	// The name could be swapped for a link between the Lstat and the open.
	info, err := f.Stat()
	if err == nil && !os.SameFile(info, linfo) {
		err = ErrSaveNotFound
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// AddSave moves an uploaded temp file, named relative to the world's folder
// as the upload helper returns it, into the saves folder as name. It refuses
// a bad name, a zip CheckSaveZip refuses (SPEC 14.5, 14.6), and a name that
// already exists: no upload overwrites a save (SPEC 5.11). The
// temp file is removed whatever happens, so the caller has nothing to clean
// up. A busy world is waited for, up to AddSaveWait, so a finished upload is
// not thrown away.
func (m *Manager) AddSave(id, name, temp string) error {
	root, err := m.OpenWorld(id)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrWorldChanged
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	defer func() { _ = root.Remove(temp) }() // gone already after a good commit
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}

	if !ValidSaveName(name) {
		return ErrSaveName
	}
	unlock, err := m.lockWait(id, m.addSaveWait)
	if err != nil {
		return err
	}
	defer unlock()

	// A restore or delete while this waited moved the folder aside. The old
	// folder can survive, temp file and all, so check the name still leads
	// to the folder opened above. The temp file is missing when the swap came
	// before the upload finished.
	if err := m.sameWorld(id, opened); err != nil {
		return err
	}
	if _, err := root.Lstat(temp); errors.Is(err, fs.ErrNotExist) {
		return ErrWorldChanged
	} else if err != nil {
		return err
	}
	if err := CheckSaveZip(root, temp); err != nil {
		return err
	}
	if _, err := readChangeable(root); err != nil {
		return err
	}
	final := path.Join(SavesDir, name)
	if _, err := root.Lstat(final); err == nil {
		return ErrSaveExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// The upload's modification time can fall inside the window of a read of
	// the save, so a players record could pass as the new save's own. The
	// record goes first: a lost record is only read again, and a failed
	// commit costs nothing else (SPEC 8.14).
	if err := removePlayersFile(root); err != nil {
		return err
	}
	// The game runs outside the world lock and can have written a save of
	// this name since the look above, so the commit never replaces one.
	beforeAddSaveCommit()
	if err := CommitNew(root, temp, final); errors.Is(err, fs.ErrExist) {
		return ErrSaveExists
	} else if err != nil {
		return err
	}
	return nil
}

// beforeAddSaveCommit runs just before AddSave publishes its file; a test
// uses it to stand in for the game writing a save of the same name.
var beforeAddSaveCommit = func() {}

// sameWorld returns ErrWorldChanged unless worlds/<id> is the folder that
// opened describes.
func (m *Manager) sameWorld(id string, opened fs.FileInfo) error {
	now, err := m.OpenWorld(id)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrWorldChanged
	}
	if err != nil {
		return err
	}
	defer func() { _ = now.Close() }()
	info, err := now.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return ErrWorldChanged
	}
	return nil
}

// SetLoadSave sets which save loads: a save's name, or empty for the newest
// (SPEC 7.11). It refuses a name the world has no save of.
func (m *Manager) SetLoadSave(id, name string) error {
	unlock, err := m.Lock(id)
	if err != nil {
		return err
	}
	defer unlock()

	root, err := m.OpenWorld(id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	meta, err := readChangeable(root)
	if err != nil {
		return err
	}

	if name != "" {
		if !ValidSaveName(name) {
			return ErrSaveNotFound
		}
		info, err := root.Lstat(path.Join(SavesDir, name))
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
			return ErrSaveNotFound
		}
		if err != nil {
			return fmt.Errorf("check save: %w", err)
		}
	}
	meta.LoadSave = name
	if err := WriteMeta(root, meta); err != nil {
		return err
	}
	m.locks.mu.Lock()
	chosen := m.locks.chosen
	m.locks.mu.Unlock()
	if chosen != nil {
		chosen(id)
	}
	return nil
}

// SetOnLoadSaveChosen gives SetLoadSave work to call once it has written
// an admin's choice of save, with the world's lock still held: the game
// controller forgets an older choice it meant to reset, so the new one is
// kept (SPEC 7.11).
func (m *Manager) SetOnLoadSaveChosen(chosen func(id string)) {
	m.locks.mu.Lock()
	defer m.locks.mu.Unlock()
	m.locks.chosen = chosen
}

// ErrSaveInFuture is returned when PrepareLoad cannot make the chosen save
// the newest because another save has a modification time in the future.
var ErrSaveInFuture = errors.New("another save in this world has a modification time in the future, so the chosen save cannot be made the one that loads. Fix the computer's clock or remove that save")

// PrepareLoad makes the world's chosen save the one the game loads, by
// setting its modification time to now (SPEC 7.11). It never sets a time
// in the future. With no chosen save it does nothing. It returns the name
// of the save that will load, empty when the world has none, and refuses a
// world a newer Foreman wrote (SPEC 5.1). The caller holds Lock(id) and the
// game is stopped.
func (m *Manager) PrepareLoad(id string) (string, error) {
	// A game that launches ends the run of mod changes (SPEC 9.4).
	m.endModRun(id)
	root, err := m.OpenWorld(id)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	meta, err := readChangeable(root)
	if err != nil {
		return "", err
	}
	if meta.LoadSave != "" {
		if !ValidSaveName(meta.LoadSave) {
			return "", ErrSaveNotFound
		}
		p := path.Join(SavesDir, meta.LoadSave)
		info, err := root.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
			return "", ErrSaveNotFound
		}
		if err != nil {
			return "", err
		}
		now := m.now()
		if err := root.Chtimes(p, now, now); err != nil {
			return "", fmt.Errorf("set the chosen save's time: %w", err)
		}
	}
	newest, found, err := newestSave(root)
	if err != nil || !found {
		return "", err
	}
	if meta.LoadSave != "" && newest.Name != meta.LoadSave {
		return "", ErrSaveInFuture
	}
	return newest.Name, nil
}

// ClearLoadSave resets which save loads to the newest, once the start that
// loaded name has reached the game (SPEC 7.11). It does nothing when the choice
// has changed since, so a choice made after the start is kept. The caller
// holds Lock(id).
func (m *Manager) ClearLoadSave(id, name string) error {
	root, err := m.OpenWorld(id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	meta, err := readChangeable(root)
	if err != nil {
		return err
	}
	if meta.LoadSave == "" || meta.LoadSave != name {
		return nil
	}
	meta.LoadSave = ""
	return WriteMeta(root, meta)
}
