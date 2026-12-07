package web

import (
	"testing"

	"github.com/toddawhittaker/foreman/internal/mods"
)

// DESIGN 8.11: a version change can bring offers in or take them out, and a
// recommended one arrives ticked, so the install grows. The redraw's
// sentence names the release chosen and every offer that came or went.
func TestAnnounceAVersionChangeNamesTheOffersThatMoved(t *testing.T) {
	p := ModPlanPage{Redraw: true,
		Form: planForm{Kind: mods.KindInstall, Names: []string{"foo"}, planNotes: planNotes{Versioned: "foo"}, Versions: map[string]string{"foo": "2.1.0"},
			Shown: []string{"keep", "qux"}},
		Plan: mods.Plan{
			Changes: []mods.Change{
				{Name: "foo", To: "2.1.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}},
				{Name: "bar", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyRecommendedBy}},
			},
			Optional: []mods.Offer{
				{Name: "keep", Of: "foo"},
				{Name: "bar", Of: "foo", Recommended: true, Chosen: true},
				{Name: "baz", Of: "foo"},
			},
		}}
	want := "Version 2.1.0 chosen for foo. Now offered: bar (recommended, ticked) and baz. No longer offered: qux. Plan updated: 2 mods change."
	if got := english(p.Announce()); got != want {
		t.Errorf("offers in and out:\n got %q\nwant %q", got, want)
	}

	// The newest release names the version the plan installs; with no offer
	// moved, the sentence says only the release and the count.
	p.Form.Versions = map[string]string{}
	p.Form.Shown = []string{"keep", "bar", "baz"}
	want = "Version 2.1.0 chosen for foo. Plan updated: 2 mods change."
	if got := english(p.Announce()); got != want {
		t.Errorf("no offer moved:\n got %q\nwant %q", got, want)
	}

	// An unticked recommended offer and a ticked optional one say so.
	p.Form.Shown = []string{"keep"}
	p.Plan.Optional[1].Chosen = false
	p.Plan.Optional[2].Chosen = true
	want = "Version 2.1.0 chosen for foo. Now offered: bar (recommended) and baz (ticked). Plan updated: 2 mods change."
	if got := english(p.Announce()); got != want {
		t.Errorf("ticks:\n got %q\nwant %q", got, want)
	}
}

// The version list htmx names as the trigger is the mod whose release was
// chosen; any other trigger names none.
func TestVersionedReadsTheTrigger(t *testing.T) {
	names := []string{"foo", "bar"}
	if got := versionedMod(modID("bar", "version"), names); got != "bar" {
		t.Errorf("bar's list: %q", got)
	}
	for _, trig := range []string{"", modID("bar", "optional"), modID("other", "version")} {
		if got := versionedMod(trig, names); got != "" {
			t.Errorf("%q: %q", trig, got)
		}
	}
}
