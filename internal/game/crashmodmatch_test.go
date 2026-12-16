package game

import (
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 5.6, 8.7, 8.10, 14.6: the mods a crash or failed run names are
// shown only when they are the world's: the mod at fault must be one of
// its own mods, found by name or else by title and version, and a clash's
// second mod is kept when the world has it, a built-in one included.
func TestWorldCrashMods(t *testing.T) {
	installed := []world.InstalledMod{
		{Name: "base", Version: "2.1.24", BuiltIn: true},
		{Name: "space-age", Title: "Space Age", Version: "2.1.24", BuiltIn: true},
		{Name: "fmexcl", Title: "Exclusive", Version: "1.0.0"},
		{Name: "fmneeder", Title: "Needer", Version: "1.0.0"},
		{Name: "even-distribution", Title: "Even Distribution", Version: "2.1.0"},
		{Name: "twin-a", Title: "Twin", Version: "1.0.0"},
		{Name: "twin-b", Title: "Twin", Version: "1.0.0"},
	}
	fatal := func(title, version string) string {
		return "The mod " + title + " (" + version + ") caused a non-recoverable error."
	}
	cases := []struct {
		name            string
		r               LoadReason
		wantMod, wantOt string
	}{
		{"by name", LoadReason{Kind: crashreasons.ModError, Mod: "fmexcl"}, "fmexcl", ""},
		{"clash, both", LoadReason{Kind: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "fmneeder"}, "fmexcl", "fmneeder"},
		{"clash, other built in", LoadReason{Kind: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "space-age"}, "fmexcl", "space-age"},
		{"clash, other not installed", LoadReason{Kind: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "elsewhere"}, "fmexcl", ""},
		{"clash, other is mod", LoadReason{Kind: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "fmexcl"}, "fmexcl", ""},
		{"clash, mod not installed", LoadReason{Kind: crashreasons.ModConflict, Mod: "elsewhere", OtherMod: "fmneeder"}, "", ""},
		{"built-in mod at fault", LoadReason{Kind: crashreasons.ModError, Mod: "space-age"}, "", ""},
		{"no mod", LoadReason{Kind: crashreasons.ModError}, "", ""},
		{"title and version", LoadReason{Kind: crashreasons.ModError, Mod: "Even Distribution", Said: fatal("Even Distribution", "2.1.0")}, "even-distribution", ""},
		{"title, other version", LoadReason{Kind: crashreasons.ModError, Mod: "Even Distribution", Said: fatal("Even Distribution", "2.0.0")}, "", ""},
		{"title, no version", LoadReason{Kind: crashreasons.ModError, Mod: "Even Distribution"}, "", ""},
		{"title of two mods", LoadReason{Kind: crashreasons.ModError, Mod: "Twin", Said: fatal("Twin", "1.0.0")}, "", ""},
		{"title of a built-in mod", LoadReason{Kind: crashreasons.ModError, Mod: "Space Age", Said: fatal("Space Age", "2.1.24")}, "", ""},
	}
	for _, tc := range cases {
		mod, other := WorldCrashMods(tc.r, installed)
		if got := nameOf(mod); got != tc.wantMod {
			t.Errorf("%s: mod %q, want %q", tc.name, got, tc.wantMod)
		}
		if got := nameOf(other); got != tc.wantOt {
			t.Errorf("%s: other %q, want %q", tc.name, got, tc.wantOt)
		}
	}
}

func nameOf(m *world.InstalledMod) string {
	if m == nil {
		return ""
	}
	return m.Name
}
