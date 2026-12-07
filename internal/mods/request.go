package mods

import (
	"slices"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

func (r *resolver) install(names []string) {
	for _, n := range names {
		t := r.targets[n]
		switch {
		case t != nil && t.builtin:
			r.conflict(Conflict{Code: ConflictBuiltIn, Mod: n})
		case t != nil:
			t.enabled, t.why = true, Reason{Code: WhyAsked}
		default:
			r.targets[n] = &target{enabled: true, why: Reason{Code: WhyAsked}}
		}
	}
}

func (r *resolver) update(names []string) {
	if len(names) == 0 {
		for n, t := range r.targets {
			if !t.builtin && !t.local {
				names = append(names, n)
			}
		}
		slices.Sort(names)
	}
	for _, n := range names {
		if t := r.installedTarget(n); t != nil {
			if t.local {
				r.conflict(Conflict{Code: ConflictLocal, Mod: n})
				continue
			}
			t.newest, t.why = true, Reason{Code: WhyAsked}
		}
	}
}

// choose holds asked mods to the releases the admin chose. The installed
// version needs no portal; any other must be a release the portal has on
// the world's line, so a posted version never reaches a download unchecked.
func (r *resolver) choose(names []string, versions map[string]string) error {
	for _, n := range names {
		v, ok := versions[n]
		t := r.targets[n]
		if !ok || t == nil || t.builtin || t.local {
			continue
		}
		if t.installed && v == t.from {
			t.version, t.release, t.fixed, t.newest = v, nil, true, false
			continue
		}
		mod, err := r.mod(n)
		if err != nil {
			return err
		}
		rel := findRelease(mod, v, r.line)
		if rel == nil {
			r.conflict(Conflict{Code: ConflictNoSuchRelease, Mod: n, Version: v})
			continue
		}
		t.version, t.release, t.fixed, t.newest = v, rel, true, false
	}
	return nil
}

// releases lists each named mod's releases on the world's line, newest
// first, for the plan page's version lists.
func (r *resolver) releases(names []string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, n := range names {
		if t := r.targets[n]; t == nil || t.builtin || t.local {
			continue
		}
		mod, err := r.mod(n)
		if err != nil {
			return nil, err
		}
		if mod == nil {
			continue
		}
		var vs []string
		for _, rel := range mod.Releases {
			if rel.FactorioVersion == r.line && !slices.Contains(vs, rel.Version) {
				vs = append(vs, rel.Version)
			}
		}
		slices.SortFunc(vs, func(a, b string) int { return world.CompareVersions(b, a) })
		out[n] = vs
	}
	return out, nil
}

func (r *resolver) enable(names []string) {
	for _, n := range names {
		if t := r.installedTarget(n); t != nil {
			t.enabled, t.why = true, Reason{Code: WhyAsked}
		}
	}
}

func (r *resolver) turnOff(names []string, remove bool) {
	for _, n := range names {
		t := r.installedTarget(n)
		if t == nil {
			continue
		}
		if remove && t.local {
			r.conflict(Conflict{Code: ConflictLocal, Mod: n})
			continue
		}
		t.enabled, t.off, t.remove, t.why = false, true, remove, Reason{Code: WhyAsked}
	}
}

// installedTarget returns the installed, non-built-in mod n, or records
// why it cannot be changed and returns nil.
func (r *resolver) installedTarget(n string) *target {
	t := r.targets[n]
	switch {
	case t == nil:
		r.conflict(Conflict{Code: ConflictNotInstalled, Mod: n})
		return nil
	case t.builtin:
		r.conflict(Conflict{Code: ConflictBuiltIn, Mod: n})
		return nil
	}
	return t
}

func (r *resolver) addUpload(u *world.ModInfo, why Reason) {
	if u == nil {
		r.conflict(Conflict{Code: ConflictBadRequest})
		return
	}
	t := r.targets[u.Name]
	switch {
	case t != nil && t.builtin:
		r.conflict(Conflict{Code: ConflictBuiltIn, Mod: u.Name})
		return
	case t != nil && t.local:
		r.conflict(Conflict{Code: ConflictLocal, Mod: u.Name})
		return
	case t == nil:
		t = &target{}
		r.targets[u.Name] = t
	}
	t.version, t.fixed, t.enabled, t.upload, t.why = u.Version, true, true, u, why
}

// sync makes the world's mods exactly the save's (SPEC 9.8, 9.10).
func (r *resolver) sync(save []SaveMod, choices map[string]Choice) ([]Unresolved, error) {
	inSave := map[string]bool{}
	var unresolved []Unresolved
	fromSave := Reason{Code: WhyFromSave}
	for _, sm := range save {
		inSave[sm.Name] = true
		t := r.targets[sm.Name]
		if t != nil && t.builtin {
			if !t.enabled {
				r.conflict(Conflict{Code: ConflictSpaceAgeOff, Mod: sm.Name})
			}
			continue
		}
		if t != nil && t.installed && t.from == sm.Version {
			t.version, t.fixed, t.enabled, t.why = sm.Version, true, true, fromSave
			continue
		}
		if t != nil && t.local {
			r.conflict(Conflict{Code: ConflictLocal, Mod: sm.Name, Version: sm.Version})
			continue
		}
		mod, err := r.mod(sm.Name)
		if err != nil {
			return nil, err
		}
		if rel := findRelease(mod, sm.Version, r.line); rel != nil {
			r.pin(sm.Name, sm.Version, rel, fromSave, "")
			continue
		}
		u := Unresolved{Name: sm.Name, Version: sm.Version, Nearest: nearest(mod, sm.Version, r.line)}
		if c, ok := choices[sm.Name]; ok {
			u.Choice = &c
		}
		unresolved = append(unresolved, u)
		switch {
		case usableChoice(u) && u.Choice.Kind == ChoiceUpload:
			r.addUpload(u.Choice.Upload, fromSave)
		case usableChoice(u) && u.Choice.Kind == ChoiceNearest:
			warn := ""
			if world.CompareVersions(u.Nearest, sm.Version) < 0 {
				warn = WarnOlderThanSave
			}
			r.pin(sm.Name, u.Nearest, findRelease(mod, u.Nearest, r.line), fromSave, warn)
		case t != nil:
			t.enabled, t.off, t.why = false, true, fromSave
		}
	}
	for n, t := range r.targets {
		if !inSave[n] && !t.builtin && t.enabled {
			t.enabled, t.off, t.why = false, true, Reason{Code: WhyNotInSave}
		}
	}
	return unresolved, nil
}

func (r *resolver) pin(name, version string, rel *modportal.Release, why Reason, warn string) {
	t := r.targets[name]
	if t == nil {
		t = &target{}
		r.targets[name] = t
	}
	t.version, t.release, t.fixed, t.enabled, t.why, t.warning = version, rel, true, true, why, warn
}
