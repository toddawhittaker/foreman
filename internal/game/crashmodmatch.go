package game

import (
	"cmp"
	"slices"

	"github.com/toddawhittaker/foreman/internal/world"
)

// WorldCrashMods is the world's installed mods a crash's or failed run's
// reason names, for the pages and the notifications to name them alike
// (SPEC 5.6, 8.7, 8.10). The names come from the game's output, which a
// mod's code can shape (SPEC 14.1, 14.6), so a mod is named only once it
// matches one the world has.
//
// mod is r.Mod as one of the world's own mods, never a built-in one: by
// name, or else by the title and version r.Said gives it by in a
// control-stage error, when exactly one mod has both. other is r.OtherMod,
// the second mod of a clash, as any mod the world has, built-in ones
// included (a mod may declare Space Age incompatible). Both are nil when
// mod is not matched, and other is nil when the world lacks it.
func WorldCrashMods(r LoadReason, installed []world.InstalledMod) (mod, other *world.InstalledMod) {
	return matchCrashMods(r.Mod, r.OtherMod, controlModVersion(r), installed)
}

// controlModVersion is the version a control-stage error gives r.Mod by,
// with its title, or "" when r's error is not one.
func controlModVersion(r LoadReason) string {
	if m := nonRecoverableRE.FindStringSubmatch(r.Said); m != nil && m[1] == r.Mod {
		return m[2]
	}
	return ""
}

// matchCrashMods is WorldCrashMods for a reason given as its mod names and
// the version a control-stage error gives mod with, "" when none.
func matchCrashMods(mod, other, version string, installed []world.InstalledMod) (*world.InstalledMod, *world.InstalledMod) {
	if mod == "" {
		return nil, nil
	}
	own := func(m world.InstalledMod) bool { return !m.BuiltIn }
	i := slices.IndexFunc(installed, func(m world.InstalledMod) bool { return own(m) && m.Name == mod })
	if i < 0 && version != "" {
		byTitle := func(m world.InstalledMod) bool {
			return own(m) && cmp.Or(m.Title, m.Name) == mod && m.Version == version
		}
		if i = slices.IndexFunc(installed, byTitle); i >= 0 && slices.ContainsFunc(installed[i+1:], byTitle) {
			// Two mods share the title and version: neither is named.
			i = -1
		}
	}
	if i < 0 {
		return nil, nil
	}
	found := installed[i]
	if other == "" || other == found.Name {
		return &found, nil
	}
	j := slices.IndexFunc(installed, func(m world.InstalledMod) bool { return m.Name == other })
	if j < 0 {
		return &found, nil
	}
	second := installed[j]
	return &found, &second
}
