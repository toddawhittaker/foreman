package web

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// countPortal answers every mod with a title unlike its name and counts
// the lookups.
type countPortal struct {
	mu    sync.Mutex
	asked map[string]int
	// slow holds every lookup until its context ends.
	slow bool
	// summary, when set, is every mod's summary.
	summary string
	// titles, when set, overrides a mod's title, as the portal's
	// "[reserved]" for a built-in mod.
	titles map[string]string
	// deps, when set, are a mod's dependencies on its 2.0 release.
	deps map[string][]string
}

func (c *countPortal) Mod(ctx context.Context, name string) (modportal.Mod, error) {
	c.mu.Lock()
	c.asked[name]++
	c.mu.Unlock()
	if c.slow {
		<-ctx.Done()
		return modportal.Mod{}, ctx.Err()
	}
	sum := "Summary of " + name
	if c.summary != "" {
		sum = c.summary
	}
	title := "Title of " + name
	if v, ok := c.titles[name]; ok {
		title = v
	}
	return modportal.Mod{Name: name, Title: title, Summary: sum, Releases: []modportal.Release{
		{Version: "1.0.0", FactorioVersion: "2.0", ReleasedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), Dependencies: c.deps[name]},
		{Version: "1.5.0", FactorioVersion: "1.1"},
	}}, nil
}

func (c *countPortal) Mods(ctx context.Context, names []string) map[string]modportal.ModResult {
	out := map[string]modportal.ModResult{}
	for _, n := range names {
		m, err := c.Mod(ctx, n)
		out[n] = modportal.ModResult{Mod: m, Err: err}
	}
	return out
}
func (c *countPortal) Search(context.Context, string, string) ([]modportal.Hit, error) {
	return nil, nil
}
func (c *countPortal) Lookup(context.Context, string, string) (modportal.Hit, error) {
	return modportal.Hit{}, nil
}
func (c *countPortal) KnownMissing(string) bool { return false }
func (c *countPortal) Download(context.Context, string, string, modportal.Release, *os.File, int64) error {
	return nil
}

// Ruling 22: an offered mod's details come from at most the plan's cap of
// lookups; the rest show by name alone. The release shown is the newest on
// the world's line, with its date.
func TestPlanFactsCapsOfferedLookups(t *testing.T) {
	cp := &countPortal{asked: map[string]int{}}
	s := &server{portal: cp}
	p := ModPlanPage{World: world.Summary{ID: "base", GameVersion: "2.0.77"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"pick"}},
		Plan: mods.Plan{Changes: []mods.Change{{Name: "pick", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}}}}}
	for i := range store.MaxModPlanNames + 10 {
		p.Plan.Optional = append(p.Plan.Optional, mods.Offer{Name: fmt.Sprintf("opt-%02d", i), Of: fmt.Sprintf("of-%02d", i)})
	}
	facts := s.planFacts(context.Background(), p)
	offered, of := 0, 0
	for n := range cp.asked {
		switch {
		case strings.HasPrefix(n, "opt-"):
			offered++
		case strings.HasPrefix(n, "of-"):
			of++
		}
	}
	if offered != store.MaxModPlanNames || of != store.MaxModPlanNames {
		t.Errorf("%d offered and %d offering mods looked up, want %d of each", offered, of, store.MaxModPlanNames)
	}
	f := facts["opt-00"]
	if f.Title != "Title of opt-00" || f.Summary != "Summary of opt-00" || f.Version != "1.0.0" || f.Released.IsZero() || !f.OnPortal {
		t.Errorf("opt-00 facts %+v", f)
	}
	last := fmt.Sprintf("opt-%02d", store.MaxModPlanNames+9)
	p.facts = facts
	if got := p.Mod(last); got.Title != last || got.Link {
		t.Errorf("an offer past the cap shows %+v, want its name without a link", got)
	}
}

// SPEC 9.2: the review page names mods by title, the title is
// the portal link, the remove cross names the title, and an offered mod's
// link and details sit outside its tick box's label.
func TestPlanShowsTitles(t *testing.T) {
	r := newTestRenderer(t)
	p := ModPlanPage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.0.77"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"k2", "lib"}}, Hash: "h",
		Plan: mods.Plan{
			Changes: []mods.Change{
				{Name: "k2", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}},
				{Name: "lib", To: "2.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}},
				{Name: "dep", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyRequiredBy, Of: "k2"}},
			},
			Optional: []mods.Offer{{Name: "opt", Of: "k2"}},
		},
		facts: map[string]ModFacts{
			"k2":  {Title: "Krastorio 2", OnPortal: true},
			"lib": {Title: "Lib", OnPortal: true},
			"dep": {Title: "Dependency", OnPortal: true},
			"opt": {Title: "Optional thing", Summary: "Does <b>things</b>", Version: "3.0.0", Released: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), OnPortal: true},
		}}
	_, body := renderIn(t, r, pageCase{"plan", "todd", 200, p}, "en")
	wantIn(t, "rows", planRows(body), "Krastorio 2 1.0.0", "Dependency 1.0.0 (Krastorio 2 needs it)")
	wantIn(t, "page", body,
		`<a href="https://mods.factorio.com/mod/k2" class="mod-title" target="_blank" rel="noopener noreferrer"><span translate="no">Krastorio 2</span>`,
		`<span class="visually-hidden">Remove <span class="ident" translate="no">Krastorio 2</span> from the plan</span>`,
		`aria-describedby="mod-opt-optional-detail"> <span class="visually-hidden" translate="no">Optional thing</span></label>`,
		// The visible reason is a second label of the box, so a click on it ticks the box.
		`<label class="plan-offer__of" for="mod-opt-optional">offered by <span class="ident" translate="no">Krastorio 2</span></label>`,
		`<a href="https://mods.factorio.com/mod/opt" class="mod-title"`, "Does &lt;b&gt;things&lt;/b&gt;", `<dd translate="no">3.0.0</dd>`, `datetime="2026-03-01`)
	// Neither label holds the title link, so a click on the link never ticks the box.
	for _, start := range []string{`<label class="check plan-offer__box"`, `<label class="plan-offer__of"`} {
		label := body[strings.Index(body, start):]
		label = label[:strings.Index(label, "</label>")]
		if strings.Contains(label, "<a ") {
			t.Errorf("the offered mod's link is inside the label %s", start)
		}
	}
	if strings.Contains(body, ">k2<") || strings.Contains(body, ">dep<") {
		t.Error("a mod shows by its name where it has a title")
	}
}

// A slow portal leaves the details out instead of holding the page.
func TestPlanFactsGiveUpOnASlowPortal(t *testing.T) {
	old := planFactsWait
	planFactsWait = 50 * time.Millisecond
	t.Cleanup(func() { planFactsWait = old })
	s := &server{portal: &countPortal{asked: map[string]int{}, slow: true}}
	p := ModPlanPage{World: world.Summary{ID: "base", GameVersion: "2.0.77"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"pick"}},
		Plan: mods.Plan{Changes: []mods.Change{{Name: "pick", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}}},
			Optional: []mods.Offer{{Name: "opt", Of: "pick"}}}}
	start := time.Now()
	facts := s.planFacts(context.Background(), p)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("planFacts took %s with a slow portal", d)
	}
	if f := facts["opt"]; f.OnPortal || f.Summary != "" {
		t.Errorf("a timed-out lookup still gave %+v", f)
	}
}

// A portal summary is cleaned like a title: a right-to-left override
// cannot turn the text around, and it is cut at 300 characters.
func TestPlanFactsCleanTheSummary(t *testing.T) {
	long := strings.Repeat("a", 400)
	s := &server{portal: &countPortal{asked: map[string]int{}, summary: "safe\u202Eevil " + long}}
	p := ModPlanPage{World: world.Summary{ID: "base", GameVersion: "2.0.77"}, Plan: mods.Plan{Optional: []mods.Offer{{Name: "opt", Of: "pick"}}}}
	got := s.planFacts(context.Background(), p)["opt"].Summary
	if strings.ContainsRune(got, '\u202E') || !strings.HasPrefix(got, "safe evil ") {
		t.Errorf("summary %q keeps the override", got)
	}
	if n := len([]rune(got)); n != maxPortalSummary+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("summary is %d characters, want %d and an ellipsis", n, maxPortalSummary+1)
	}
}

// Ruling 15: the review page's heading, conflicts and fix buttons name a mod
// by its title where it has one, and by its name where it has none.
func TestPlanTextsUseTitles(t *testing.T) {
	p := ModPlanPage{World: world.Summary{ID: "base", Name: "Base"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"k2"}},
		Have: []world.InstalledMod{{Name: "inst", Title: "Installed one", Enabled: true}},
		Plan: mods.Plan{Conflicts: []mods.Conflict{
			{Code: mods.ConflictIncompatible, Mod: "k2", Other: "inst"},
			{Code: mods.ConflictNotOnPortal, Mod: "bare"},
		}},
		facts: map[string]ModFacts{"k2": {Title: "Krastorio 2", OnPortal: true}, "inst": {Title: "Installed one"}}}
	if got := english(p.Heading()); !strings.Contains(got, "Krastorio 2") || strings.Contains(got, "k2") {
		t.Errorf("heading %q", got)
	}
	rows := p.Conflicts()
	if got := english(rows[0].Text); !strings.Contains(got, "Krastorio 2") || !strings.Contains(got, "Installed one") || strings.Contains(got, "k2") || strings.Contains(got, "inst ") {
		t.Errorf("conflict %q", got)
	}
	if got := english(rows[0].Fix); !strings.Contains(got, "Installed one") {
		t.Errorf("fix %q", got)
	}
	if got := english(rows[1].Text); !strings.Contains(got, "bare") {
		t.Errorf("a mod without a title falls back to its name: %q", got)
	}
}

// Ruling 15: the panel's warnings and its screen-reader messages name the
// other mod by title.
func TestPlanPanelWarningsAndMessagesUseTitles(t *testing.T) {
	tr := planTree{plan: mods.Plan{Conflicts: []mods.Conflict{{Code: mods.ConflictIncompatible, Mod: "a", Other: "b"}}},
		title: func(n string) string { return "Title of " + n }, titles: map[string]string{}, changes: map[string]mods.Change{}}
	if got := warnTexts(tr.warnings("a")); !slices.Equal(got, []string{"Cannot run with Title of b"}) {
		t.Errorf("a's warnings %v", got)
	}
	if got := warnTexts(tr.warnings("b")); !slices.Equal(got, []string{"Cannot run with Title of a"}) {
		t.Errorf("b's warnings %v", got)
	}
}

// The portal titles the built-in mods "[reserved]" (and "quality" in lower
// case); the plan panel and the review page say the game's own name
// instead, and never ask the portal for one (SPEC 9.7, 22.3).
func TestBuiltinModsHaveTheGamesNames(t *testing.T) {
	cp := &countPortal{asked: map[string]int{}, titles: map[string]string{
		"space-age": "[reserved]", "elevated-rails": "[reserved]", "base": "[reserved]", "quality": "quality"}}
	s := &server{portal: cp}
	ctx := context.Background()
	conflicts := []mods.Conflict{
		{Code: mods.ConflictIncompatible, Mod: "se", Other: "space-age"},
		{Code: mods.ConflictIncompatible, Mod: "se", Other: "quality"},
		{Code: mods.ConflictSpaceAgeOff, Mod: "rails-mod", Other: "elevated-rails"},
	}
	tr := planTree{plan: mods.Plan{Conflicts: conflicts}, title: func(n string) string { return s.portalTitle(ctx, n) },
		titles: map[string]string{}, changes: map[string]mods.Change{}}
	if got := warnTexts(tr.warnings("se")); !slices.Equal(got, []string{"Cannot run with Space Age", "Cannot run with Quality"}) {
		t.Errorf("panel warnings %v", got)
	}
	p := ModPlanPage{World: world.Summary{ID: "w", Name: "W", GameVersion: "2.0.77"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"se"}},
		Plan: mods.Plan{Conflicts: conflicts}}
	p.facts = s.planFacts(ctx, p)
	var texts []string
	for _, r := range p.Conflicts() {
		texts = append(texts, english(r.Text))
	}
	all := strings.Join(texts, " | ")
	if strings.Contains(all, "[reserved]") || !strings.Contains(all, "Space Age") || !strings.Contains(all, "Quality") || !strings.Contains(all, "Elevated Rails") {
		t.Errorf("review conflicts %q", all)
	}
	for _, n := range []string{"space-age", "quality", "elevated-rails", "base"} {
		if cp.asked[n] > 0 {
			t.Errorf("asked the portal for built-in %s", n)
		}
	}
}

// A ticked recommended mod is in the plan's changes as well as offered; its
// row still shows its summary, version and date, behind a closed "Details"
// foldout beside the tick box, never inside its label (SPEC 9.2).
func TestPlanTickedRecommendedShowsItsDetails(t *testing.T) {
	s := &server{portal: &countPortal{asked: map[string]int{}}}
	p := ModPlanPage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.0.77"}, Form: planForm{Kind: mods.KindInstall, Names: []string{"k2"}}, Hash: "h",
		Plan: mods.Plan{
			Changes: []mods.Change{
				{Name: "k2", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyAsked}},
				{Name: "rec", To: "1.0.0", Action: mods.ActInstall, Why: mods.Reason{Code: mods.WhyRecommendedBy, Of: "k2"}},
			},
			Optional: []mods.Offer{{Name: "rec", Of: "k2", Chosen: true, Recommended: true}},
		}}
	p.facts = s.planFacts(context.Background(), p)
	if f := p.facts["rec"]; f.Summary != "Summary of rec" || f.Version != "1.0.0" || f.Released.IsZero() {
		t.Fatalf("ticked recommended mod's facts %+v, want its summary, version and date", f)
	}
	_, body := renderIn(t, newTestRenderer(t), pageCase{"plan", "todd", 200, p}, "en")
	start := strings.Index(body, `<fieldset id="plan-recommended">`)
	if start < 0 {
		t.Fatal("no recommended mods section")
	}
	rec := body[start:]
	rec = rec[:strings.Index(rec, "</fieldset>")]
	wantIn(t, "recommended row", rec,
		` checked aria-describedby="mod-rec-optional-detail">`,
		`<details class="disclosure plan-offer__more">`,
		`<summary>Details</summary>`,
		`<div id="mod-rec-optional-detail" class="plan-offer__detail">`,
		"Summary of rec", `<dd translate="no">1.0.0</dd>`)
	if strings.Contains(rec, "<details class=\"disclosure plan-offer__more\" open") {
		t.Error("the details foldout starts open")
	}
	label := rec[strings.Index(rec, `<label class="check plan-offer__box"`):]
	label = label[:strings.Index(label, "</label>")]
	if strings.Contains(label, "<details") {
		t.Error("the foldout is inside the tick box's label, so opening it would tick the box")
	}
	if d := strings.Index(rec, "<details"); d > strings.Index(rec, "Summary of rec") {
		t.Error("the summary is outside the foldout")
	}
}

// warnTexts is each warning's words in English.
func warnTexts(ws []PlanWarning) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = english(w.Msg)
	}
	return out
}
