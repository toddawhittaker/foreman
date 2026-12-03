package world

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Refusals of a mod change. Nothing was changed.
var (
	ErrModsChanged = errors.New("the world's mods changed after the plan was made, so nothing was changed. Check the new plan, then apply again")
	ErrBuiltinMod  = errors.New("built-in mods are not installed, removed or turned on and off by hand; they follow the world's Space Age setting")
	ErrLocalMod    = errors.New("this mod is installed as a folder, and Foreman never replaces a folder mod")
	ErrModFile     = errors.New("this is not a mod zip in the world's mods folder")
	ErrNotStaged   = errors.New("this is not a staged mod file")
)

// PrefixModStaging starts the name of a mod zip staged at the top of the
// worlds folder. It starts with PrefixPartial, so startup recovery clears it,
// and it is its own, so a mod change never takes another upload in progress.
const PrefixModStaging = PrefixPartial + "mod-"

// stagedModMaxAge is how long a staged mod waits for its plan to be applied
// before a new staging removes it (SPEC 6.11).
const stagedModMaxAge = time.Hour

// StageMod creates an empty temp file at the top of the worlds folder for
// a mod being downloaded or uploaded. It sits outside every world, so no
// snapshot holds it, and startup recovery removes it after a crash. Staged
// mods older than an hour are removed first, so abandoned uploads do not
// eat the disk. The caller writes, syncs and closes the file, then passes
// name in ModChange.Add, or removes it with RemoveStaged.
func (m *Manager) StageMod() (f *os.File, name string, err error) {
	worlds, err := m.OpenWorlds()
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = worlds.Close() }()
	return CreateModTemp(worlds)
}

// CreateModTemp creates an empty staged mod file at the top of root, the
// worlds folder, and returns it open with its name. Staged mods older than
// an hour are removed first, for uploads as well as downloads.
func CreateModTemp(root *os.Root) (*os.File, string, error) {
	removeOldStagedMods(root, time.Now())
	return createTempNamed(root, PrefixModStaging+randomSuffix(), FileMode)
}

// removeOldStagedMods removes the staged mods last written before
// stagedModMaxAge ago. A failure leaves the file for startup recovery.
func removeOldStagedMods(worlds *os.Root, now time.Time) {
	entries, err := fs.ReadDir(worlds.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), PrefixModStaging) {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > stagedModMaxAge {
			_ = worlds.Remove(e.Name())
		}
	}
}

// StagedPath is where a staged file is, for ReadModZip.
func (m *Manager) StagedPath(name string) string {
	return filepath.Join(m.dirs.Worlds, name)
}

// ReadStaged reads the info.json of a staged mod zip. A name that is not a
// staged mod's is ErrNotStaged, so a crafted name reads nothing; a staged
// file that is gone is fs.ErrNotExist.
func (m *Manager) ReadStaged(name string) (ModInfo, error) {
	if !isStagedName(name) {
		return ModInfo{}, ErrNotStaged
	}
	worlds, err := m.OpenWorlds()
	if err != nil {
		return ModInfo{}, err
	}
	defer func() { _ = worlds.Close() }()
	return readModZipIn(worlds, name)
}

// RemoveStaged removes a staged file; one already gone is fine.
func (m *Manager) RemoveStaged(name string) error {
	if !isStagedName(name) {
		return ErrNotStaged
	}
	worlds, err := m.OpenWorlds()
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	if err := worlds.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// isStagedName reports whether name is a staged mod file at the top of the
// worlds folder. Another upload's temp file also starts with PrefixPartial
// but is not a staged mod, so it is never read or removed here.
func isStagedName(name string) bool {
	return strings.HasPrefix(name, PrefixModStaging) && path.Base(name) == name && !strings.ContainsAny(name, `/\`)
}

// placed is one staged file and the name it takes in mods/.
type placed struct {
	staged, file string
	info         ModInfo
}

// ApplyModsHeld applies a mod change to the world's mods folder. The caller
// holds Lock(id) and has stopped or saved the game; before is the snapshot
// ModSnapshotHeld gave, and any other is refused (SPEC 6.2, 9.4). It
// refuses, changing nothing, when the folder
// no longer matches fingerprint, for a built-in mod, and for a change that
// would replace a folder mod. Then it sets aside the zips it replaces or
// removes, places the new zips, writes mod-list.json keeping what the game
// wrote that Foreman does not know, writes mod-settings.dat and the record
// of chosen mods. A step that fails undoes every step before it, so the
// world keeps its old mods whole and never a mix; an error says which step
// failed. The staged files are removed whatever happens.
func (m *Manager) ApplyModsHeld(id string, before Snapshot, change ModChange, fingerprint string) error {
	worlds, err := m.OpenWorlds()
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	defer func() {
		for _, s := range change.Add {
			if isStagedName(s) {
				_ = worlds.Remove(s) // gone already once placed
			}
		}
	}()
	if err := m.checkSnapshotFirst(id, before); err != nil {
		return err
	}
	root, err := openDir(worlds, id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	meta, err := readChangeable(root)
	if err != nil {
		return err
	}
	if got, err := modsFingerprint(root); err != nil {
		return err
	} else if got != fingerprint {
		return ErrModsChanged
	}
	if err := checkSettingsSeen(root, change); err != nil {
		return err
	}

	adds, err := checkChange(worlds, root, meta, change)
	if err != nil {
		return err
	}

	// A Generated world has no list yet; without one the game turns on
	// every built-in mod, Space Age included.
	if err := m.EnsureModList(id); err != nil {
		return fmt.Errorf("write the default %s: %w", ModListFile, err)
	}
	list, err := ReadSmallFile(root, path.Join(ModsDir, ModListFile), MaxModList)
	if err != nil {
		return err
	}
	newList, err := editModList(list, adds, change.Enabled)
	if err != nil {
		return err
	}
	// The zips move by rename; only the two small files take new space.
	if err := CheckSpace(m.dirs.Worlds, uint64(len(newList)+len(change.Settings))); err != nil {
		return err
	}

	u, err := newModUndo(worlds, root, id)
	if err != nil {
		return err
	}
	if err := u.apply(m, meta, change, adds, newList); err != nil {
		if uerr := u.rollback(); uerr != nil {
			return fmt.Errorf("the mods could not be changed: %w; putting the old mods back also failed (%w), so restore the %q snapshot to go back", err, uerr, LabelBeforeMods)
		}
		u.finish()
		return fmt.Errorf("the mods could not be changed, and the old mods were put back: %w", err)
	}
	u.finish()
	return nil
}

// Steps of a mod change where a test may inject a fault.
const (
	modStepPlaced   = "placed"
	modStepList     = "list"
	modStepSettings = "settings"
	modStepChosen   = "chosen"
)

// modStepFault, when set by a test, fails the step it names.
// It is one global: tests that set it must not run in parallel.
var modStepFault func(step string) error

func stepFault(step string) error {
	if modStepFault == nil {
		return nil
	}
	return modStepFault(step)
}

// PrefixModUndo starts the name of the folder, at the top of the worlds
// folder, that holds the zips a mod change replaces or removes until the
// change is whole: PrefixModUndo + world ID + "-" + a random suffix. It
// does not start with PrefixPartial, so startup recovery does not throw it
// away as a leftover: RecoverModUndo puts its zips back instead.
const PrefixModUndo = ".mod-undo-"

// modUndoWorld gives the world ID in the name of a folder of set-aside
// zips, and false for any other name.
func modUndoWorld(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, PrefixModUndo)
	if !ok {
		return "", false
	}
	i := strings.LastIndexByte(rest, '-')
	if i < 0 {
		return "", false
	}
	return rest[:i], ValidID(rest[:i])
}

// RecoverModUndo runs at startup, after interrupted restores are settled,
// and settles each mod change a crash stopped part way (SPEC 6.2, 9.4). It
// moves each zip the change set aside back into its world's mods folder
// when the folder lacks that file, warns that the world's mods may be part
// changed and that the "Before mod change" snapshot is the way back, and
// removes the folder. A zip that cannot be moved back is kept, with its
// folder, and logged. Failures are logged, never returned: they leave the
// world as the crash did, which a start must not refuse.
func RecoverModUndo(worldsDir string, log *slog.Logger) {
	worlds, err := openFolder(worldsDir)
	if err != nil {
		log.Error("could not check for interrupted mod changes", "error", err)
		return
	}
	defer func() { _ = worlds.Close() }()
	entries, err := fs.ReadDir(worlds.FS(), ".")
	if err != nil {
		log.Error("could not check for interrupted mod changes", "error", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), PrefixModUndo) {
			continue
		}
		recoverModUndoDir(worlds, e.Name(), log)
	}
}

func recoverModUndoDir(worlds *os.Root, dir string, log *slog.Logger) {
	id, ok := modUndoWorld(dir)
	if ok {
		if info, err := worlds.Lstat(id); err != nil || !info.IsDir() {
			ok = false
		}
	}
	if !ok {
		log.Warn("removed the mods set aside by an interrupted mod change, since their world is gone", "path", dir)
		_ = worlds.RemoveAll(dir)
		return
	}
	mods := path.Join(id, ModsDir)
	if err := worlds.Mkdir(mods, DirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		log.Error("could not put back the mods set aside by an interrupted mod change", "world", id, "error", err)
		return
	}
	if info, err := worlds.Lstat(mods); err != nil || !info.IsDir() {
		log.Error("could not put back the mods set aside by an interrupted mod change, since the world's mods folder is not a folder", "world", id)
		return
	}
	entries, err := fs.ReadDir(worlds.FS(), dir)
	if err != nil {
		log.Error("could not put back the mods set aside by an interrupted mod change", "world", id, "error", err)
		return
	}
	var back []string
	failed := false
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		to := path.Join(mods, e.Name())
		if _, err := worlds.Lstat(to); err == nil {
			continue
		}
		if err := worlds.Rename(path.Join(dir, e.Name()), to); err != nil {
			log.Error("could not put back a mod set aside by an interrupted mod change", "world", id, "file", e.Name(), "error", err)
			failed = true
			continue
		}
		back = append(back, e.Name())
	}
	if len(back) > 0 {
		if root, err := openDir(worlds, id); err == nil {
			_ = syncDir(root, ModsDir)
			_ = root.Close()
		}
	}
	log.Warn("a mod change was interrupted, so the world's mods may be part changed; the mods it had set aside were put back. Check the world's mods, or restore its \"Before mod change\" snapshot to go back",
		"world", id, "put back", back)
	if !failed {
		_ = worlds.RemoveAll(dir)
	}
}

// modUndo records each step of a mod change so a failed change can be
// undone whole: the next start then sees the old mods, list, settings and
// record of chosen mods, never a mix (SPEC 6.2, 9.4). The caller holds the
// world's lock.
type modUndo struct {
	worlds, root *os.Root
	id, dir      string
	// aside are zips moved from mods/ into dir, placed the new zips in
	// mods/, in the order each was done.
	aside, placed []string
	// small holds the old bytes of each small file written, nil for one
	// that did not exist.
	small map[string][]byte
	// keep is set when a rollback failed, so the zips set aside stay.
	keep bool
}

func newModUndo(worlds, root *os.Root, id string) (*modUndo, error) {
	dir := PrefixModUndo + id + "-" + randomSuffix()
	if err := Mkdir(worlds, dir); err != nil {
		return nil, err
	}
	return &modUndo{worlds: worlds, root: root, id: id, dir: dir, small: map[string][]byte{}}, nil
}

// apply makes the change, recording each step. The zips it replaces or
// removes are set aside first, then the new zips placed, then mod-list.json,
// mod-settings.dat and the record of chosen mods written.
func (u *modUndo) apply(m *Manager, meta Meta, change ModChange, adds []placed, newList []byte) error {
	var replaced []string
	replaced = append(replaced, change.Remove...)
	for _, a := range adds {
		if _, err := u.root.Lstat(path.Join(ModsDir, a.file)); err == nil {
			replaced = append(replaced, a.file)
		}
	}
	for _, file := range replaced {
		if err := u.worlds.Rename(path.Join(u.id, ModsDir, file), path.Join(u.dir, file)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("set aside the old file %s: %w", file, err)
		}
		u.aside = append(u.aside, file)
	}
	for _, a := range adds {
		if err := u.worlds.Rename(a.staged, path.Join(u.id, ModsDir, a.file)); err != nil {
			return fmt.Errorf("place %s: %w", a.file, err)
		}
		u.placed = append(u.placed, a.file)
		if err := stepFault(modStepPlaced); err != nil {
			return err
		}
	}
	if len(adds) > 0 {
		if err := syncDir(u.root, ModsDir); err != nil {
			return fmt.Errorf("place the new mods: %w", err)
		}
	}
	if err := stepFault(modStepList); err != nil {
		return err
	}
	if err := u.write(path.Join(ModsDir, ModListFile), newList, MaxModList); err != nil {
		return fmt.Errorf("write %s: %w", ModListFile, err)
	}
	if change.Settings != nil {
		if err := stepFault(modStepSettings); err != nil {
			return err
		}
		if err := u.write(path.Join(ModsDir, ModSettingsFile), change.Settings, MaxModSettings); err != nil {
			return fmt.Errorf("write %s: %w", ModSettingsFile, err)
		}
	}
	if change.Chosen != nil {
		if err := stepFault(modStepChosen); err != nil {
			return err
		}
		// The record is written last, and whole, so a failure leaves the
		// old one.
		if err := m.writeChosen(u.root, u.id, meta, change.Chosen); err != nil {
			return fmt.Errorf("save the record of chosen mods: %w", err)
		}
	}
	return nil
}

// write replaces a small file, keeping its old bytes for a rollback.
func (u *modUndo) write(name string, data []byte, limit int64) error {
	old, err := ReadSmallFile(u.root, name, limit)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	case err != nil:
		return err
	case old == nil:
		old = []byte{}
	}
	u.small[name] = old
	return WriteFileAtomic(u.root, name, data)
}

// rollback undoes every recorded step, latest first, and returns the
// first failure.
func (u *modUndo) rollback() error {
	var errs []error
	for name, old := range u.small {
		if old == nil {
			if err := u.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if err := WriteFileAtomic(u.root, name, old); err != nil {
			errs = append(errs, err)
		}
	}
	for _, file := range slices.Backward(u.placed) {
		if err := u.root.Remove(path.Join(ModsDir, file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, file := range slices.Backward(u.aside) {
		if err := u.worlds.Rename(path.Join(u.dir, file), path.Join(u.id, ModsDir, file)); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		u.keep = true
		return errs[0]
	}
	if len(u.placed)+len(u.aside) > 0 {
		if err := syncDir(u.root, ModsDir); err != nil {
			return err
		}
	}
	return nil
}

// finish removes the folder of set-aside zips, unless a failed rollback
// left zips in it. A folder left is settled by RecoverModUndo at the next
// start.
func (u *modUndo) finish() {
	if !u.keep {
		_ = u.worlds.RemoveAll(u.dir)
	}
}

// writeChosen saves the record of chosen mods, keeping only names still
// installed, so a removed mod leaves the record (SPEC 9.6).
func (m *Manager) writeChosen(root *os.Root, id string, meta Meta, chosen []string) error {
	installed, err := m.Mods(id)
	if err != nil {
		return err
	}
	keep := []string{}
	for _, mod := range installed {
		if slices.Contains(chosen, mod.Name) && !slices.Contains(keep, mod.Name) {
			keep = append(keep, mod.Name)
		}
	}
	meta.ChosenMods = keep
	return WriteMeta(root, meta)
}

// CheckModChange refuses, as ApplyModsHeld would, a change that adds a
// built-in or folder mod, a file that is not a staged mod zip, or removes
// what is not a zip in mods/. It changes nothing, so a change bound to be
// refused is refused before the game is stopped. The caller holds Lock(id).
func (m *Manager) CheckModChange(id string, change ModChange) error {
	worlds, err := m.OpenWorlds()
	if err != nil {
		return err
	}
	defer func() { _ = worlds.Close() }()
	root, err := openDir(worlds, id)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	meta, err := readChangeable(root)
	if err != nil {
		return err
	}
	if err := checkSettingsSeen(root, change); err != nil {
		return err
	}
	_, err = checkChange(worlds, root, meta, change)
	return err
}

// MaxModSettings is the largest mod-settings.dat Foreman reads, compares
// or accepts as an upload. Real files are a few kilobytes.
const MaxModSettings = 4 << 20

// SettingsHash is the lowercase hex SHA-256 of a mod-settings.dat's bytes (nil
// for a world with none): what a settings form records as the file it was drawn
// from, and ModChange.SettingsSeen compares.
func SettingsHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// checkSettingsSeen refuses, with ErrModsChanged, a change that carries new
// settings drawn from a mod-settings.dat the world no longer holds. An empty
// SettingsSeen skips the check, as an upload does. A missing file counts as
// empty. The caller holds Lock(id), so the file cannot change before the
// write that follows.
func checkSettingsSeen(root *os.Root, change ModChange) error {
	if change.Settings == nil || change.SettingsSeen == "" {
		return nil
	}
	b, err := ReadSmallFile(root, path.Join(ModsDir, ModSettingsFile), MaxModSettings)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if SettingsHash(b) != change.SettingsSeen {
		return ErrModsChanged
	}
	return nil
}

// checkChange reads and names the staged zips of a change and refuses one
// that cannot be applied.
func checkChange(worlds, root *os.Root, meta Meta, change ModChange) ([]placed, error) {
	builtin := BuiltinMods(meta.GameVersion)
	local, err := localMods(root)
	if err != nil {
		return nil, err
	}
	adds, err := checkAdds(worlds, change.Add, builtin, local)
	if err != nil {
		return nil, err
	}
	if err := checkRemoves(root, change.Remove, adds); err != nil {
		return nil, err
	}
	for name := range change.Enabled {
		if slices.Contains(builtin, name) {
			return nil, ErrBuiltinMod
		}
	}
	return adds, nil
}

// localMods names the mods installed as folders in mods/.
func localMods(root *os.Root) (map[string]bool, error) {
	entries, err := fs.ReadDir(root.FS(), ModsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out[modFromFileName(e.Name()).Name] = true
		}
	}
	return out, nil
}

// checkAdds reads each staged zip and names it, refusing a built-in or
// folder mod and two files of the same name.
func checkAdds(worlds *os.Root, staged []string, builtin []string, local map[string]bool) ([]placed, error) {
	var out []placed
	seen := map[string]bool{}
	for _, s := range staged {
		if !isStagedName(s) {
			return nil, ErrNotStaged
		}
		info, err := readModZipIn(worlds, s)
		if err != nil {
			return nil, err
		}
		if slices.Contains(builtin, info.Name) {
			return nil, ErrBuiltinMod
		}
		if local[info.Name] {
			return nil, ErrLocalMod
		}
		file := ModFileName(info)
		if seen[file] {
			return nil, fmt.Errorf("%s is added twice", file)
		}
		seen[file] = true
		out = append(out, placed{staged: s, file: file, info: info})
	}
	return out, nil
}

// checkRemoves refuses a name that is not a zip in mods/, or one the same
// change places.
func checkRemoves(root *os.Root, files []string, adds []placed) error {
	for _, file := range files {
		if !strings.HasSuffix(file, ".zip") || strings.HasPrefix(file, ".") || path.Base(file) != file || strings.Contains(file, `\`) {
			return ErrModFile
		}
		info, err := root.Lstat(path.Join(ModsDir, file))
		if err != nil || !info.Mode().IsRegular() {
			return ErrModFile
		}
		for _, a := range adds {
			if a.file == file {
				return fmt.Errorf("%s is both added and removed", file)
			}
		}
	}
	return nil
}

// editModList sets each mod's enabled state in mod-list.json and lists the
// added mods as on unless enabled says otherwise. Keys Foreman does not
// know, at the top or in an entry, are kept.
func editModList(list []byte, adds []placed, enabled map[string]bool) ([]byte, error) {
	var doc map[string]json.RawMessage
	var entries []map[string]json.RawMessage
	bad := fmt.Errorf("read %s: it is not valid JSON of the expected shape", ModListFile)
	if json.Unmarshal(list, &doc) != nil || doc == nil {
		return nil, bad
	}
	if raw, ok := doc["mods"]; ok && json.Unmarshal(raw, &entries) != nil {
		return nil, bad
	}
	want := map[string]bool{}
	for _, a := range adds {
		want[a.info.Name] = true
	}
	for name, on := range enabled {
		want[name] = on
	}
	listed := map[string]bool{}
	for _, e := range entries {
		var name string
		if json.Unmarshal(e["name"], &name) != nil {
			continue
		}
		listed[name] = true
		if on, ok := want[name]; ok {
			e["enabled"] = jsonBool(on)
		}
	}
	var added []string
	for name := range want {
		if !listed[name] {
			added = append(added, name)
		}
	}
	slices.Sort(added)
	for _, name := range added {
		n, _ := json.Marshal(name)
		entries = append(entries, map[string]json.RawMessage{"name": n, "enabled": jsonBool(want[name])})
	}
	mods, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	doc["mods"] = mods
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func jsonBool(b bool) json.RawMessage {
	if b {
		return json.RawMessage("true")
	}
	return json.RawMessage("false")
}
