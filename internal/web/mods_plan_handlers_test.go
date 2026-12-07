package web

import (
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/world"
)

// An offered mod the plan does not install shows its newest release on
// the world's line and that release's date, past a release on another
// line; of two releases of one version, the date is the later one's.
func TestModPlanOfferFactsShowsTheNewestReleaseOnTheLine(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2024, 1, d, 0, 0, 0, 0, time.UTC) }
	rel := func(v, line string, d int) modportal.Release {
		return modportal.Release{Version: v, FactorioVersion: line, ReleasedAt: day(d)}
	}
	tests := []struct {
		name     string
		releases []modportal.Release
		version  string
		released time.Time
	}{
		{"newest of several", []modportal.Release{rel("1.0.0", "2.0", 1), rel("1.1.0", "2.0", 2)}, "1.1.0", day(2)},
		{"another line in between", []modportal.Release{rel("1.0.0", "2.0", 1), rel("1.1.0", "2.1", 2), rel("1.2.0", "2.0", 3)}, "1.2.0", day(3)},
		{"newest on another line", []modportal.Release{rel("1.0.0", "2.0", 1), rel("1.2.0", "2.1", 3)}, "1.0.0", day(1)},
		{"two releases of one version", []modportal.Release{rel("1.0.0", "2.0", 1), rel("1.1.0", "2.0", 2), rel("1.1.0", "2.0", 4)}, "1.1.0", day(4)},
		{"none on the line", []modportal.Release{rel("1.0.0", "1.1", 1)}, "", time.Time{}},
	}
	page := ModPlanPage{World: world.Summary{GameVersion: "2.0.72"}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := offerFacts(ModFacts{}, modportal.Mod{Name: "m", Releases: tc.releases}, page, false)
			if f.Version != tc.version || !f.Released.Equal(tc.released) {
				t.Errorf("facts %s from %v, want %s from %v", f.Version, f.Released, tc.version, tc.released)
			}
		})
	}
	// The plan's own version wins over the newest.
	planned := page
	planned.Plan.Changes = []mods.Change{{Name: "m", To: "1.0.0"}}
	f := offerFacts(ModFacts{}, modportal.Mod{Name: "m", Releases: tests[0].releases}, planned, false)
	if f.Version != "1.0.0" || !f.Released.Equal(day(1)) {
		t.Errorf("planned facts %s from %v, want 1.0.0", f.Version, f.Released)
	}
}
