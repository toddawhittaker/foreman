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
	built := builtins(w)
	// on maps each mod that will be enabled to its dependency strings.
	on := map[string][]string{}
	for n, enabled := range built {
		if enabled {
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
		builtinOn, builtin := built[d.Name]
		if c, ok := depConflict(name, d, enabled, builtin && !builtinOn); ok {
			add(c)
		}
	}
	others := make([]string, 0, len(on))
	for n := range on {
		others = append(others, n)
	}
	slices.Sort(others)
	for _, n := range others {
		for _, s := range on[n] {
			// The planned mod will be on, so n's own rule against it
			// counts, said from the planned mod's side.
			if d, err := ParseDep(s); err == nil && d.Name == name {
				if c, ok := depConflict(n, d, true, false); ok {
					add(Conflict{Code: c.Code, Mod: name, Other: n})
				}
			}
		}
	}
	return out
}

// builtins maps each mod built into the world's game version to whether
// it is on: a Space Age mod only while the world has Space Age (SPEC 9.7).
func builtins(w World) map[string]bool {
	spaceAge := map[string]bool{}
	for _, n := range world.SpaceAgeMods(w.GameVersion) {
		spaceAge[n] = true
	}
	out := map[string]bool{}
	for _, n := range world.BuiltinMods(w.GameVersion) {
		out[n] = !spaceAge[n] || w.SpaceAge
	}
	return out
}

// depConflict is the clash that mod's dependency d makes, if any, given
// whether d's mod will be on and whether it is a built-in mod that is off:
// d marks a mod that is on incompatible, or d needs a Space Age mod while
// Space Age is off (SPEC 9.2, 9.7). A required mod that is merely missing
// is not a clash here; the resolver pulls it in or reports it itself.
func depConflict(mod string, d Dep, on, builtinOff bool) (Conflict, bool) {
	switch {
	case d.Kind == Incompatible && on:
		return Conflict{Code: ConflictIncompatible, Mod: mod, Other: d.Name}, true
	case d.required() && builtinOff:
		return Conflict{Code: ConflictSpaceAgeOff, Mod: mod, Other: d.Name}, true
	}
	return Conflict{}, false
}

// NewestDeps are the dependency strings of a mod's newest release on line,
// or nil when it has none there.
func NewestDeps(m modportal.Mod, line string) []string {
	if rel := m.Newest(line, nil); rel != nil {
		return rel.Dependencies
	}
	return nil
}
