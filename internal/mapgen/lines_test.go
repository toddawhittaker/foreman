package mapgen

import (
	"fmt"
	"slices"
	"testing"
)

func TestLinesAreTheNamesOfTheSupportedList(t *testing.T) {
	var names []string
	for _, l := range supported {
		names = append(names, l.Name)
	}
	if !slices.Equal(Lines, names) {
		t.Errorf("Lines = %v, want %v", Lines, names)
	}
}

func TestLineOfAcceptsALineOrARelease(t *testing.T) {
	for v, want := range map[string]string{"1.1": "1.1", "2.0": "2.0", "2.0.72": "2.0", "2.1.24": "2.1", "1.1.110.3": "1.1"} {
		if got, ok := LineOf(v); !ok || got.Name != want {
			t.Errorf("LineOf(%q) = %q, %v; want %q, true", v, got.Name, ok, want)
		}
	}
	for _, v := range []string{"", "2", "2.2", "2.2.0", "2.10.1", "3.0.1", "0.17.79", "v2.0.1", "2.0.x", " 2.0", "2.0.", "stable"} {
		if got, ok := LineOf(v); ok {
			t.Errorf("LineOf(%q) = %q, true; want it refused", v, got.Name)
		}
	}
}

func TestLineOfGivesEachLineItsMods(t *testing.T) {
	cases := map[string]struct{ spaceAge, alwaysOn []string }{
		"1.1": {nil, nil},
		"2.0": {[]string{"elevated-rails", "quality", "space-age"}, nil},
		"2.1": {[]string{"elevated-rails", "quality", "space-age"}, []string{"recycler"}},
	}
	for v, want := range cases {
		got, _ := LineOf(v)
		if !slices.Equal(got.SpaceAgeMods, want.spaceAge) || !slices.Equal(got.AlwaysOnMods, want.alwaysOn) {
			t.Errorf("LineOf(%s) = %+v", v, got)
		}
	}
}

func TestLineOfReturnsCopiesOfTheModLists(t *testing.T) {
	l, _ := LineOf("2.1")
	l.SpaceAgeMods[0] = "changed"
	again, _ := LineOf("2.1")
	if again.SpaceAgeMods[0] == "changed" {
		t.Error("a caller changed the list's mods")
	}
}

// Adding a line to the list is all it takes for the helpers to know it.
func TestALineAddedToTheListIsSeen(t *testing.T) {
	old := supported
	t.Cleanup(func() { supported = old })
	supported = append(slices.Clone(old), GameLine{Name: "2.2"})
	if l, ok := LineOf("2.2.3"); !ok || l.Name != "2.2" {
		t.Errorf("LineOf(2.2.3) = %q, %v", l.Name, ok)
	}
	if got, ok := Line("2.2.3"); !ok || got != "2.2" {
		t.Errorf("Line(2.2.3) = %q, %v", got, ok)
	}
}

// Each line's own facts: its terrain keys, its achievement rules and the
// patches where its map-settings layout changes (SPEC 5.6).
func TestEachLineKnowsItsOwnFacts(t *testing.T) {
	keys11 := TerrainKeys{"control-setting:moisture:frequency:multiplier", "control-setting:aux:frequency:multiplier",
		"control-setting:moisture:bias", "control-setting:aux:bias"}
	keys2x := TerrainKeys{"control:moisture:frequency", "control:aux:frequency", "control:moisture:bias", "control:aux:bias"}
	cases := map[string]struct {
		keys    TerrainKeys
		rules   []achievementRule
		layouts []string // the layout of x.0, x.12, x.13, x.17, x.18, x.30
		planets bool
	}{
		"1.1": {keys11, rules11, []string{"1.1.0", "1.1.0", "1.1.0", "1.1.0", "1.1.0", "1.1.0"}, false},
		"2.0": {keys2x, append(slices.Clone(rules2x), rules20...), []string{"2.0.0", "2.0.0", "2.0.0", "2.0.0", "2.0.0", "2.0.0"}, true},
		"2.1": {keys2x, append(slices.Clone(rules2x), rules21...), []string{"2.1.0", "2.1.0", "2.1.13", "2.1.13", "2.1.18", "2.1.18"}, true},
	}
	for line, want := range cases {
		if k, ok := TerrainKeysOf(line); !ok || k != want.keys {
			t.Errorf("%s: terrain keys %+v, %v", line, k, ok)
		}
		got := achievementRules(line)
		if !slices.Equal(got[len(enemyRules(line)):], want.rules) {
			t.Errorf("%s: achievement rules %v", line, got)
		}
		for i, p := range []int{0, 12, 13, 17, 18, 30} {
			if l, ok := MapSettingsLayout(fmt.Sprintf("%s.%d", line, p)); !ok || l != want.layouts[i] {
				t.Errorf("%s.%d: layout %q, %v; want %q", line, p, l, ok, want.layouts[i])
			}
		}
		if c := Builtin(line, true); c.NoPlanets == want.planets || c.SpaceAge != want.planets {
			t.Errorf("%s: catalogue NoPlanets %v, SpaceAge %v", line, c.NoPlanets, c.SpaceAge)
		}
	}
	if got := achievementRules("3.0"); len(got) != 0 {
		t.Errorf("an unknown line has rules: %v", got)
	}
}

func TestOnlyTheLinesWithSpaceAgeModsHaveSpaceAge(t *testing.T) {
	for v, want := range map[string]bool{"1.1": false, "2.0": true, "2.1": true} {
		if l, _ := LineOf(v); l.HasSpaceAge() != want {
			t.Errorf("%s: HasSpaceAge = %v", v, !want)
		}
	}
}

// The built-in mods are base and every line's own mods, each once (SPEC 9.7).
func TestBuiltinModsAreEveryLinesOwnMods(t *testing.T) {
	want := []string{"base", "elevated-rails", "quality", "space-age", "recycler"}
	if got := BuiltinMods(); !slices.Equal(got, want) {
		t.Errorf("BuiltinMods() = %v, want %v", got, want)
	}
}
