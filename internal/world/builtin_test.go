package world

import (
	"slices"
	"testing"

	"github.com/toddawhittaker/foreman/internal/mapgen"
)

// Every line in mapgen.Lines, the one list of supported lines, is supported
// here with the built-in mods the list gives it (SPEC 9.7, 10.8).
func TestBuiltinModsFollowTheSupportedLines(t *testing.T) {
	for _, name := range mapgen.Lines {
		line, _ := mapgen.LineOf(name)
		v := name + ".0"
		if !SupportedGameVersion(v) {
			t.Errorf("%s is listed but not supported", v)
		}
		if !slices.Equal(SpaceAgeMods(v), line.SpaceAgeMods) {
			t.Errorf("SpaceAgeMods(%s) = %v, want %v", v, SpaceAgeMods(v), line.SpaceAgeMods)
		}
		want := slices.Concat([]string{ModBase}, line.AlwaysOnMods, line.SpaceAgeMods)
		if got := BuiltinMods(v); !slices.Equal(got, want) {
			t.Errorf("BuiltinMods(%s) = %v, want %v", v, got, want)
		}
	}
	if SupportedGameVersion("9.9.0") || BuiltinMods("9.9.0") != nil || SpaceAgeMods("9.9.0") != nil {
		t.Error("a line that is not listed is supported")
	}
}

// Space Age exists from 2.0: a line or release can have it only when its
// line ships the Space Age mods, and never on a line Foreman does not
// support (SPEC 9.7).
func TestHasSpaceAge(t *testing.T) {
	for v, want := range map[string]bool{
		"1.1.110": false, "2.0.72": true, "2.1.24": true,
		"1.1": false, "2.0": true, "3.0.1": false, "": false, "stable": false,
	} {
		if got := HasSpaceAge(v); got != want {
			t.Errorf("HasSpaceAge(%q) = %v, want %v", v, got, want)
		}
	}
}
