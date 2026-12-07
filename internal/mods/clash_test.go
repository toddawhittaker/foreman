package mods

import (
	"context"
	"slices"
	"testing"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

func TestClashes(t *testing.T) {
	sa := World{GameVersion: "2.0.72", SpaceAge: true}
	vanilla := World{GameVersion: "2.0.72"}
	withMods := func(w World, m ...world.InstalledMod) World { w.Mods = m; return w }
	incompat := func(other string) Conflict { return Conflict{Code: ConflictIncompatible, Mod: "se", Other: other} }
	tests := []struct {
		name    string
		w       World
		planned map[string][]string
		deps    []string
		want    []Conflict
	}{
		{"no deps", sa, nil, nil, nil},
		{"! space-age with Space Age on", sa, nil, []string{"base", "! space-age"}, []Conflict{incompat("space-age")}},
		{"! quality with Space Age on", sa, nil, []string{"!quality"}, []Conflict{incompat("quality")}},
		{"! space-age with Space Age off", vanilla, nil, []string{"! space-age"}, nil},
		{"needs space-age with Space Age off", vanilla, nil, []string{"space-age >= 2.0.0"},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "space-age"}}},
		{"~ needs elevated-rails with Space Age off", vanilla, nil, []string{"~ elevated-rails"},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "elevated-rails"}}},
		{"optional space-age with Space Age off", vanilla, nil, []string{"? space-age", "(?) quality"}, nil},
		{"needs space-age with Space Age on", sa, nil, []string{"space-age"}, nil},
		{"1.1 world has no DLC", World{GameVersion: "1.1.110"}, nil, []string{"space-age", "! quality"}, nil},
		{"! installed enabled mod", withMods(vanilla, world.InstalledMod{Name: "krastorio2", Enabled: true}), nil,
			[]string{"! krastorio2"}, []Conflict{incompat("krastorio2")}},
		{"! installed disabled mod", withMods(vanilla, world.InstalledMod{Name: "krastorio2"}), nil,
			[]string{"! krastorio2"}, nil},
		{"! planned mod", vanilla, map[string][]string{"krastorio2": nil}, []string{"! krastorio2"}, []Conflict{incompat("krastorio2")}},
		{"! mod not in world", vanilla, nil, []string{"! krastorio2"}, nil},
		{"installed mod declares ! row", withMods(vanilla, world.InstalledMod{Name: "k2", Enabled: true, Dependencies: []string{"! se"}}), nil,
			nil, []Conflict{incompat("k2")}},
		{"disabled mod declares ! row", withMods(vanilla, world.InstalledMod{Name: "k2", Dependencies: []string{"! se"}}), nil, nil, nil},
		{"planned mod declares ! row", vanilla, map[string][]string{"k2": {"base", "!se"}}, nil, []Conflict{incompat("k2")}},
		{"both ways said once", vanilla, map[string][]string{"k2": {"! se"}}, []string{"! k2"}, []Conflict{incompat("k2")}},
		{"the row itself in the plan", vanilla, map[string][]string{"se": {"! se"}}, []string{"! se"}, nil},
		{"malformed dep skipped", sa, nil, []string{"!!", "! space-age"}, []Conflict{incompat("space-age")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Clashes(tc.w, tc.planned, "se", tc.deps)
			if !slices.Equal(conflictKeys(got), conflictKeys(tc.want)) {
				t.Fatalf("Clashes = %+v, want %+v", got, tc.want)
			}
			// The row's caution and the plan agree: installing the row with
			// the planned mods gives the same clashes (SPEC 9.1, 9.2).
			if _, self := tc.planned["se"]; self {
				return
			}
			line := GameLine(tc.w.GameVersion)
			p := portal{"se": {rel("1.0.0", line, tc.deps...)}}
			names := []string{"se"}
			for n, deps := range tc.planned {
				p[n] = []modportal.Release{rel("1.0.0", line, deps...)}
				names = append(names, n)
			}
			w := tc.w
			w.Mods = nil
			for _, m := range tc.w.Mods {
				w.Mods = append(w.Mods, installed(m.Name, "1.0.0", m.Enabled, m.Dependencies...))
				p[m.Name] = []modportal.Release{rel("1.0.0", line, m.Dependencies...)}
			}
			plan, err := Resolve(context.Background(), w, Request{Kind: KindInstall, Names: names}, p.lookup)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if a, b := clashPairs(got), clashPairs(plan.Conflicts); !slices.Equal(a, b) {
				t.Errorf("the caution says %v, the plan says %v", a, b)
			}
		})
	}
}

// clashPairs is the sorted set of clashes as code and the two names in
// order, so a clash said from either side reads the same.
func clashPairs(cs []Conflict) []string {
	var out []string
	for _, c := range cs {
		if c.Code != ConflictIncompatible && c.Code != ConflictSpaceAgeOff {
			continue
		}
		a, b := c.Mod, c.Other
		if a > b {
			a, b = b, a
		}
		if k := string(c.Code) + " " + a + " " + b; !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func conflictKeys(cs []Conflict) []string {
	var out []string
	for _, c := range cs {
		out = append(out, string(c.Code)+" "+c.Mod+" "+c.Other)
	}
	return out
}

func TestNewestDeps(t *testing.T) {
	m := modportal.Mod{Releases: []modportal.Release{
		{Version: "0.7.10", FactorioVersion: "2.0", Dependencies: []string{"old"}},
		{Version: "0.7.64", FactorioVersion: "2.0", Dependencies: []string{"! space-age"}},
		{Version: "0.8.0", FactorioVersion: "2.1", Dependencies: []string{"other line"}},
	}}
	if got := NewestDeps(m, "2.0"); !slices.Equal(got, []string{"! space-age"}) {
		t.Errorf("NewestDeps(2.0) = %v", got)
	}
	if got := NewestDeps(m, "1.1"); got != nil {
		t.Errorf("NewestDeps(1.1) = %v, want nil", got)
	}
}

// The two clash rules SPEC 9.2 and 9.7 name, said the same way by the
// resolver and by the caution before planning: a mod that needs a Space
// Age mod while Space Age is off, and a world mod that marks the new mod
// incompatible.
func TestClashRulesInResolveAndClashes(t *testing.T) {
	vanilla := World{GameVersion: game}
	sa := World{GameVersion: game, SpaceAge: true}
	k2 := func(w World, enabled bool) World {
		w.Mods = []world.InstalledMod{installed("k2", "1.0.0", enabled, "! se")}
		return w
	}
	tests := []struct {
		name      string
		w         World
		deps      []string
		inResolve []Conflict
		inClashes []Conflict
	}{
		{"needs space-age, Space Age off", vanilla, []string{"space-age"},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "space-age"}},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "space-age"}}},
		{"needs quality unordered, Space Age off", vanilla, []string{"~ quality"},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "quality"}},
			[]Conflict{{Code: ConflictSpaceAgeOff, Mod: "se", Other: "quality"}}},
		{"needs space-age, Space Age on", sa, []string{"space-age"}, nil, nil},
		{"recommends space-age, Space Age off", vanilla, []string{"(?) space-age"}, nil, nil},
		{"enabled world mod marks it incompatible", k2(vanilla, true), nil,
			[]Conflict{{Code: ConflictIncompatible, Mod: "k2", Other: "se"}},
			[]Conflict{{Code: ConflictIncompatible, Mod: "se", Other: "k2"}}},
		{"disabled world mod marks it incompatible", k2(vanilla, false), nil, nil, nil},
		{"it marks an enabled world mod incompatible", k2(vanilla, true), []string{"! k2"},
			[]Conflict{{Code: ConflictIncompatible, Mod: "k2", Other: "se"}, {Code: ConflictIncompatible, Mod: "se", Other: "k2"}},
			[]Conflict{{Code: ConflictIncompatible, Mod: "se", Other: "k2"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := portal{"se": {rel("1.0.0", "2.0", tc.deps...)}, "k2": {rel("1.0.0", "2.0", "! se")}}
			plan := resolve(t, p, tc.w, Request{Kind: KindInstall, Names: []string{"se"}})
			if !slices.Equal(conflictKeys(plan.Conflicts), conflictKeys(tc.inResolve)) {
				t.Errorf("Resolve conflicts %+v, want %+v", plan.Conflicts, tc.inResolve)
			}
			if got := Clashes(tc.w, nil, "se", tc.deps); !slices.Equal(conflictKeys(got), conflictKeys(tc.inClashes)) {
				t.Errorf("Clashes %+v, want %+v", got, tc.inClashes)
			}
		})
	}
}
