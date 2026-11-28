package mods

import (
	"slices"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Clashes says, before a mod is planned, why it may not run in a world:
// the rules of check, over the world's enabled mods and the plan's mods
// (SPEC 9.1, 9.2, 9.7). deps are the dependency strings of the newest
// release of name on the world's line; planned maps each mod the plan
// installs to its dependency strings. Mod is always name; Other is the
// mod it clashes with.
func Clashes(w World, planned map[string][]string, name string, deps []string) []Conflict {
	spaceAge := map[string]bool{}
	for _, n := range world.SpaceAgeMods(w.GameVersion) {
		spaceAge[n] = true
	}
	// on maps each mod that will be enabled to its dependency strings.
	on := map[string][]string{}
	for _, n := range world.BuiltinMods(w.GameVersion) {
		if !spaceAge[n] || w.SpaceAge {
			on[n] = nil
		}
	}
	for _, m := range w.Mods {
		if m.Enabled && !m.BuiltIn {
			on[m.Name] = m.Dependencies
		}
	}
	for n, d := range planned {
		on[n] = d
	}
	delete(on, name)

	var out []Conflict
	add := func(c Conflict) {
		if !slices.ContainsFunc(out, func(o Conflict) bool { return o.Code == c.Code && o.Other == c.Other }) {
			out = append(out, c)
		}
	}
	for _, s := range deps {
		d, err := ParseDep(s)
		if err != nil || d.Name == name {
			continue
		}
		_, enabled := on[d.Name]
		switch {
		case d.Kind == Incompatible && enabled:
			add(Conflict{Code: ConflictIncompatible, Mod: name, Other: d.Name})
		case d.required() && spaceAge[d.Name] && !w.SpaceAge:
			add(Conflict{Code: ConflictSpaceAgeOff, Mod: name, Other: d.Name})
		}
	}
	others := make([]string, 0, len(on))
	for n := range on {
		others = append(others, n)
	}
	slices.Sort(others)
	for _, n := range others {
		for _, s := range on[n] {
			if d, err := ParseDep(s); err == nil && d.Kind == Incompatible && d.Name == name {
				add(Conflict{Code: ConflictIncompatible, Mod: name, Other: n})
			}
		}
	}
	return out
}

// NewestDeps are the dependency strings of a mod's newest release on line,
// or nil when it has none there.
func NewestDeps(m modportal.Mod, line string) []string {
	if rel := findRelease(&m, newestOnLine(m, line), line); rel != nil {
		return rel.Dependencies
	}
	return nil
}
