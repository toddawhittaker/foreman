package world

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/savefile"
)

// ProblemKind names one reason the pre-start check stops a start.
type ProblemKind string

// Pre-start problems (SPEC 7.4).
const (
	// ProblemModMissing: a mod in the save has no file in the world.
	ProblemModMissing ProblemKind = "mod-missing"
	// ProblemSpaceAgeOff: the save uses Space Age but the world has it off.
	ProblemSpaceAgeOff ProblemKind = "space-age-off"
	// ProblemSaveUnreadable: Foreman could not read the save.
	ProblemSaveUnreadable ProblemKind = "save-unreadable"
	// ProblemSaveNewer: the save was made by a newer game than the world's.
	ProblemSaveNewer ProblemKind = "save-newer"
	// ProblemSaveUnsupported: the save was made by a game version Foreman
	// does not support.
	ProblemSaveUnsupported ProblemKind = "save-unsupported"
	// ProblemNoSave: there is no save to load.
	ProblemNoSave ProblemKind = "no-save"
	// ProblemModListSpaceAge: mod-list.json disagrees with the Space Age flag.
	ProblemModListSpaceAge ProblemKind = "mod-list-space-age"
	// ProblemGameVersion: the world's game version is not one Foreman runs.
	ProblemGameVersion ProblemKind = "game-version"
	// ProblemModDisabled: a mod in the save has its file but is turned off.
	ProblemModDisabled ProblemKind = "mod-disabled"
	// ProblemModGameVersion: enabled mods were made for another Factorio
	// than the one the game runs, so the game would refuse to load.
	ProblemModGameVersion ProblemKind = "mod-game-version"
	// ProblemModGone: enabled mods are at versions the mod portal no
	// longer offers, so players' games cannot download them to join. The
	// game package finds it, since it needs the portal.
	ProblemModGone ProblemKind = "mod-gone"
	// ProblemStaleControls: an Unfinished world's map settings name an
	// autoplace control its mods no longer have, so the game cannot make
	// the map. The game package finds it, since it needs the planet list.
	ProblemStaleControls ProblemKind = "stale-controls"
)

// Problem is one reason not to start, in words for the admin.
type Problem struct {
	Kind ProblemKind
	// Text says what the game would delete, or why it cannot start.
	Text string
	// StartAnyway is true when the admin may start after a confirmation
	// (SPEC 7.4): only mod and Space Age mismatches and an unreadable save.
	StartAnyway bool
	// Mods names the mods a missing or disabled mod problem is about.
	Mods []string
	// The facts Text is made from, so a page can word it in any language
	// (SPEC 22.3). Save is the save the problem is about, "" for a world
	// without one. GameVersion is the world's version, or the one it would
	// run. Names are the mods a Space Age problem is about, and SpaceAge
	// whether the world has it on. Detail is the reader's own error, and
	// Cause the error itself, so a page can tell its reason with errors.Is.
	Save, SaveVersion, GameVersion, Detail string
	Names                                  []string
	SpaceAge                               bool
	Cause                                  error
	// World and Groups word a mod game version problem: the mods by the
	// Factorio they were made for, largest group first. UpdateTo is the
	// newer release line to advise, or "" to advise updating the mods for
	// the running line, Minor.
	World, UpdateTo, Minor string
	Groups                 []ModGroup
	// Gone words a mod gone problem: each mod and the version installed.
	Gone []GoneMod
	// Titles are the installed mods' titles by name, for the mods the
	// problem names; a mod with none shows by its name (SPEC 9.15).
	Titles map[string]string
}

// Title is a mod's title for words about it, or its name when it has none.
func (p Problem) Title(name string) string {
	if t := p.Titles[name]; t != "" {
		return t
	}
	return name
}

// TitleOf maps mod names to their titles, keeping a name that has none.
func (p Problem) TitleOf(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = p.Title(n)
	}
	return out
}

// InstalledTitles maps a world's installed mods to their titles from
// info.json; a mod with none, or a mods folder that cannot be read, gives
// no entry.
func (m *Manager) InstalledTitles(id string) map[string]string {
	installed, err := m.Mods(id)
	if err != nil {
		return nil
	}
	titles := map[string]string{}
	for _, mod := range installed {
		if mod.Title != "" {
			titles[mod.Name] = mod.Title
		}
	}
	return titles
}

// GoneMod is a mod at a version the mod portal no longer offers. Update is
// the newest release on the world's game line, or "" when there is none.
type GoneMod struct {
	Name, Version, Update string
	// Title is the mod's title from info.json, "" when it has none.
	Title string
}

// ModGroup is the mods made for one Factorio version: the first few names,
// cut to length, and how many more there are.
type ModGroup struct {
	Version string
	Count   int
	Shown   []string
	More    int
}

// PreCheck is the result of the pre-start check.
type PreCheck struct {
	// Save is the save that will load, or empty when there is none.
	Save string
	// SaveVersion is the game version that wrote Save; zero when the save
	// could not be read.
	SaveVersion savefile.Version
	Problems    []Problem
	// PortalUnchecked is set when the mod portal could not be asked in
	// time, so the world starts without knowing whether players can
	// download its mods (SPEC 7.4).
	PortalUnchecked bool
}

// OK reports whether the world can start with no confirmation.
func (p PreCheck) OK() bool { return len(p.Problems) == 0 }

// CanStartAnyway reports whether every problem allows "Start anyway".
func (p PreCheck) CanStartAnyway() bool {
	for _, pr := range p.Problems {
		if !pr.StartAnyway {
			return false
		}
	}
	return len(p.Problems) > 0
}

// PreStartCheck reads the save that will load and compares it with the
// world's mods, Space Age flag and game version (SPEC 7.4). It changes
// nothing. An error means the check itself could not run.
func (m *Manager) PreStartCheck(id string) (PreCheck, error) {
	return m.PreStartCheckAt(id, "")
}

// PreStartCheckAt is PreStartCheck as if the world ran game version, so an
// update can be checked before anything changes (SPEC 10.3). An empty
// version means the world's own.
func (m *Manager) PreStartCheckAt(id, version string) (PreCheck, error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return PreCheck{}, err
	}
	defer func() { _ = root.Close() }()
	meta, err := ReadMeta(root)
	if err != nil {
		return PreCheck{}, err
	}
	if version != "" {
		meta.GameVersion = version
	}

	var out PreCheck
	if !SupportedGameVersion(meta.GameVersion) {
		out.Problems = append(out.Problems, Problem{Kind: ProblemGameVersion, GameVersion: meta.GameVersion,
			Text: fmt.Sprintf("The world is set to Factorio %s. Foreman runs only Factorio %s.", meta.GameVersion, supportedLines("and"))})
		return out, nil
	}
	mods, err := readModList(root)
	if err != nil {
		return PreCheck{}, err
	}
	present, err := presentMods(root)
	if err != nil {
		return PreCheck{}, err
	}
	if p, bad := modListSpaceAge(meta, mods); bad {
		out.Problems = append(out.Problems, p)
	}
	// The mod version problem is worded once the save's version is known,
	// and sits where the mod checks are.
	modAt := len(out.Problems)
	running, wrong := modVersionMismatch(root, meta, mods)
	finish := func() (PreCheck, error) {
		if len(wrong) > 0 {
			p := modVersionProblem(meta.Name, running, wrong)
			out.Problems = slices.Insert(out.Problems, modAt, p)
		}
		// A drop the admin confirmed in a mod change since the last launch
		// is passed (SPEC 7.4, 9.4).
		if drops := m.confirmedDrops(id); len(drops) > 0 {
			out.Problems = slices.DeleteFunc(out.Problems, func(p Problem) bool { return DropConfirmed(p, drops) })
		}
		if titles := m.InstalledTitles(id); len(titles) > 0 {
			for i := range out.Problems {
				out.Problems[i].Titles = titles
			}
		}
		return out, nil
	}

	name, found, err := loadName(root, meta)
	if err != nil {
		return PreCheck{}, err
	}
	if !found && meta.NewMap != nil {
		// The first start makes the map; the start script only does so
		// while saves/ holds no zip (SPEC 5.6, 7.4).
		return finish()
	}
	if !found {
		out.Problems = append(out.Problems, Problem{Kind: ProblemNoSave,
			Text: "The world has no save. Upload a save first; without one the game would make a new map."})
		return finish()
	}
	save, err := m.readSave(id, name)
	if errors.Is(err, ErrSaveNotFound) {
		out.Problems = append(out.Problems, Problem{Kind: ProblemNoSave, Save: name,
			Text: fmt.Sprintf("The save chosen to load, %s, is no longer in the world. Choose another save.", name)})
		return finish()
	}
	out.Save = name
	var unsupported *savefile.UnsupportedVersionError
	switch {
	case errors.As(err, &unsupported):
		out.Problems = append(out.Problems, Problem{Kind: ProblemSaveUnsupported, Save: name, SaveVersion: unsupported.Version.String(),
			Text: fmt.Sprintf("The save %s was made by Factorio %s. Foreman runs only saves from Factorio %s.", name, unsupported.Version, supportedLines("and"))})
		return finish()
	case isSaveFormatError(err):
		out.Problems = append(out.Problems, Problem{Kind: ProblemSaveUnreadable, StartAnyway: true, Save: name, Detail: err.Error(), Cause: err,
			Text: fmt.Sprintf("Foreman could not read the save %s (%v), so its mods could not be checked.", name, err)})
		return finish()
	case err != nil:
		return PreCheck{}, err
	}
	out.SaveVersion = save.Version
	out.Problems = append(out.Problems, compareSave(meta, mods, present, name, save)...)
	return finish()
}

// DropConfirmed reports whether drops, the mods the admin confirmed the game
// deletes from the save, cover problem p: a mod in the save that is missing
// or off, or Space Age content on a world with it off, where every mod p
// names is confirmed (SPEC 7.4, 9.4).
func DropConfirmed(p Problem, drops []string) bool {
	var names []string
	switch p.Kind {
	case ProblemModMissing, ProblemModDisabled:
		names = p.Mods
	case ProblemSpaceAgeOff:
		names = p.Names
	default:
		return false
	}
	return len(names) > 0 && !slices.ContainsFunc(names, func(n string) bool { return !slices.Contains(drops, n) })
}

// loadName is the single decision of which save the game will load: the one
// world.json chooses, else the newest (SPEC 7.4, 7.11). found is false only
// when none is chosen and the world has no save. A chosen save that is gone
// from the folder is still returned, for the caller to report.
func loadName(root *os.Root, meta Meta) (name string, found bool, err error) {
	if meta.LoadSave != "" {
		return meta.LoadSave, true, nil
	}
	newest, found, err := newestSave(root)
	return newest.Name, found, err
}

// LoadTarget is the save the game would load now, with its size and
// modification time: the one the pre-start check reads (SPEC 7.4, 7.11).
// found is false when the world has no save, or the chosen save is gone.
// It reads the folder only; a save read, a players record or a factory map
// is valid while this is the save it was made from (SPEC 8.16).
func (m *Manager) LoadTarget(id string) (Save, bool, error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return Save{}, false, err
	}
	defer func() { _ = root.Close() }()
	meta, err := ReadMeta(root)
	if err != nil {
		return Save{}, false, err
	}
	name, found, err := loadName(root, meta)
	if err != nil || !found || !plainSaveName(name) {
		return Save{}, false, err
	}
	info, err := root.Lstat(path.Join(SavesDir, name))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return Save{}, false, nil
	}
	if err != nil {
		return Save{}, false, err
	}
	return Save{Name: name, Size: info.Size(), ModTime: info.ModTime()}, true, nil
}

// SaveMods reads the game version and mod list of one save of the world,
// for sync from save (SPEC 9.8, 9.9). It refuses a save it cannot parse.
func (m *Manager) SaveMods(id, save string) (savefile.Save, error) {
	return m.readSave(id, save)
}

// readSave opens and reads one save of the world.
func (m *Manager) readSave(id, name string) (savefile.Save, error) {
	f, info, err := m.OpenSave(id, name)
	if err != nil {
		return savefile.Save{}, err
	}
	defer func() { _ = f.Close() }()
	return savefile.Read(f, info.Size())
}

// isSaveFormatError reports whether err says the save's bytes are bad, as
// opposed to a failure reading the disk.
func isSaveFormatError(err error) bool {
	for _, e := range []error{savefile.ErrNotZip, savefile.ErrNoLevelData, savefile.ErrFormat, savefile.ErrTruncated} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// modListSpaceAge checks that mod-list.json enables the Space Age mods
// exactly when the world's flag is on (SPEC 7.4). A mod the file lists as
// disabled or leaves out counts as not enabled; with no mod-list.json the
// game enables every built-in mod.
func modListSpaceAge(meta Meta, mods modList) (Problem, bool) {
	dlc := SpaceAgeMods(meta.GameVersion)
	var on, off []string
	for _, name := range dlc {
		if !mods.found || mods.enabled[name] {
			on = append(on, name)
		} else {
			off = append(off, name)
		}
	}
	switch {
	case meta.SpaceAge && len(off) > 0:
		return Problem{Kind: ProblemModListSpaceAge, SpaceAge: true, Names: off,
			Text: fmt.Sprintf("Space Age is on for this world, but mod-list.json does not enable %s: it lists them as disabled or leaves them out. Fix the mod list before starting.", strings.Join(off, ", "))}, true
	case !meta.SpaceAge && len(on) > 0:
		return Problem{Kind: ProblemModListSpaceAge, Names: on,
			Text: fmt.Sprintf("Space Age is off for this world, but mod-list.json enables %s (or the file is missing, so the game enables them). Fix the mod list before starting.", strings.Join(on, ", "))}, true
	}
	return Problem{}, false
}

// compareSave lists what the game would delete from save, and refuses a
// save newer than the world's game version.
func compareSave(meta Meta, mods modList, present map[string]bool, name string, save savefile.Save) []Problem {
	world := parseGameVersion(meta.GameVersion)
	if compareVersion(save.Version, world) > 0 {
		return []Problem{{Kind: ProblemSaveNewer, Save: name, SaveVersion: save.Version.String(), GameVersion: meta.GameVersion,
			Text: fmt.Sprintf("The save %s was made by Factorio %s, newer than this world's Factorio %s. An older game cannot load it.", name, save.Version, meta.GameVersion)}}
	}
	builtin := map[string]bool{}
	for _, b := range BuiltinMods(meta.GameVersion) {
		builtin[b] = true
	}
	dlc := map[string]bool{}
	for _, d := range SpaceAgeMods(meta.GameVersion) {
		dlc[d] = true
	}
	var usesDLC, missing, disabled []string
	for _, mod := range save.Mods {
		switch {
		case dlc[mod.Name]:
			if !meta.SpaceAge {
				usesDLC = append(usesDLC, mod.Name)
			}
		case builtin[mod.Name]:
		case !present[mod.Name]:
			missing = append(missing, mod.Name)
		case mods.disabled[mod.Name]:
			disabled = append(disabled, mod.Name)
		}
	}
	var out []Problem
	if len(usesDLC) > 0 {
		out = append(out, Problem{Kind: ProblemSpaceAgeOff, StartAnyway: true, Save: name, Names: usesDLC,
			Text: fmt.Sprintf("%s uses Space Age (%s), but Space Age is off for this world.", name, strings.Join(usesDLC, ", "))})
	}
	if len(missing) > 0 {
		files := "no file for it"
		if len(missing) > 1 {
			files = "no files for them"
		}
		out = append(out, Problem{Kind: ProblemModMissing, StartAnyway: true, Mods: missing, Save: name,
			Text: fmt.Sprintf("%s uses %s, but this world has %s.", name, strings.Join(missing, ", "), files)})
	}
	if len(disabled) > 0 {
		is := "it is"
		if len(disabled) > 1 {
			is = "they are"
		}
		out = append(out, Problem{Kind: ProblemModDisabled, StartAnyway: true, Mods: disabled, Save: name,
			Text: fmt.Sprintf("%s uses %s, but %s turned off in this world.", name, strings.Join(disabled, ", "), is)})
	}
	return out
}
