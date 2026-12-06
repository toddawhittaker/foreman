package web

import (
	"context"
	"net/http"
	"testing"

	"github.com/toddawhittaker/foreman/internal/mods"
)

// pinOf is the version a world's saved pick is pinned to; "" is none.
func (g *modsRig) pinOf(id, name string) string {
	g.t.Helper()
	list, err := g.store.ModPlan(context.Background(), id)
	if err != nil {
		g.t.Fatal(err)
	}
	for _, m := range list {
		if m.Name == name {
			return m.Version
		}
	}
	g.t.Fatalf("%s is not a pick", name)
	return ""
}

// A version chosen on the review page is saved with the pick, so the review
// opened again without its draft, as Continue or the Mods tab opens it,
// still pins it; choosing "newest" again clears it (SPEC 9.14).
func TestReviewVersionIsSavedWithThePick(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	g.portal.AddZip("alpha", "1.1.0")
	g.portal.AddZip("beta", "1.0.0")
	id := g.world20("Base")
	g.pick(id, "alpha", "beta")
	_, body := g.getStatus(kindPlanPath(id, mods.KindInstall, ""))
	v := planValues(t, body)
	v.Set(versionPrefix+"alpha", "1.0.0")
	if rec := g.harness.post(modsPath(id)+"/plan/redraw", v, withCookie(g.cookie)); rec.Code != http.StatusSeeOther {
		t.Fatalf("redraw: %d", rec.Code)
	}
	if got := g.pinOf(id, "alpha"); got != "1.0.0" {
		t.Errorf("alpha pinned to %q, want 1.0.0", got)
	}
	if got := g.pinOf(id, "beta"); got != "" {
		t.Errorf("beta pinned to %q, want none", got)
	}
	code, body := g.getStatus(kindPlanPath(id, mods.KindInstall, ""))
	if code != http.StatusOK {
		t.Fatalf("review %d\n%.2000s", code, body)
	}
	wantIn(t, "review again", body, `<option value="1.0.0" selected>`)
	// With script the redraw saves too, and "newest" clears the pin.
	v = planValues(t, body)
	v.Set(versionPrefix+"alpha", "")
	rec := g.harness.post(modsPath(id)+"/plan/redraw", v, withCookie(g.cookie), withHeader("HX-Request", "true"), withHeader("HX-Trigger", modID("alpha", "version")))
	if rec.Code != http.StatusOK {
		t.Fatalf("htmx redraw: %d", rec.Code)
	}
	if got := g.pinOf(id, "alpha"); got != "" {
		t.Errorf("alpha still pinned to %q after choosing the newest", got)
	}
}
