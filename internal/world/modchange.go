package world

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
// would replace a folder mod. Then it places the new zips, writes
// mod-list.json keeping what the game wrote that Foreman does not know,
// removes the replaced zips and writes mod-settings.dat. Each step leaves
// a folder the game can load, and an error says which step failed. The
// staged files are removed whatever happens.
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

	for i, a := range adds {
		if err := worlds.Rename(a.staged, path.Join(id, ModsDir, a.file)); err != nil {
			return fmt.Errorf("place %s (%d of %d new mods placed, nothing else changed): %w", a.file, i, len(adds), err)
		}
	}
	if len(adds) > 0 {
		if err := syncDir(root, ModsDir); err != nil {
			return fmt.Errorf("the new mods were placed, but %s was not updated: %w", ModListFile, err)
		}
	}
	if err := WriteFileAtomic(root, path.Join(ModsDir, ModListFile), newList); err != nil {
		return fmt.Errorf("the new mods were placed, but %s was not updated: %w", ModListFile, err)
	}
	for _, file := range change.Remove {
		if err := root.Remove(path.Join(ModsDir, file)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the mods were changed, but the old file %s was not removed: %w", file, err)
		}
	}
	if change.Settings != nil {
		if err := WriteFileAtomic(root, path.Join(ModsDir, ModSettingsFile), change.Settings); err != nil {
			return fmt.Errorf("the mods were changed, but %s was not written: %w", ModSettingsFile, err)
		}
	}
	if change.Chosen != nil {
		if err := m.writeChosen(root, id, meta, change.Chosen); err != nil {
			return fmt.Errorf("the mods were changed, but the record of chosen mods was not saved: %w", err)
		}
	}
	return nil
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
