package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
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

// An upload of a picked mod clears its saved pin and keeps the pick, so the
// review opened again from the picks keeps the uploaded release instead of
// going back to the old pin (SPEC 9.14).
func TestUploadClearsThePin(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("flib", "0.12.9")
	g.portal.AddZip("flib", "0.12.10")
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base")
	g.pick(id, "flib", "alpha")
	if err := g.store.SetModPlanVersions(context.Background(), id, map[string]string{"flib": "0.12.9"}); err != nil {
		t.Fatal(err)
	}
	rep := g.postMultipart(modsPath(id)+"/upload", [][2]string{{"kind", "upload"}}, "mod", "flib.zip", modZip(t, "flib", "0.12.10"))
	if rep.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d\n%.2000s", rep.StatusCode, rep.body)
	}
	g.wantRedirectTo(PathServerResult, g.post(modsPath(id)+"/plan", planValues(t, rep.body)))
	if err := g.waitResult(id, game.AuditMods); err != nil {
		t.Fatal(err)
	}
	if got := g.pinOf(id, "flib"); got != "" {
		t.Errorf("flib still pinned to %q after the upload", got)
	}
	_, body := g.getStatus(kindPlanPath(id, mods.KindInstall, ""))
	if rows := planRows(body); strings.Contains(rows, "0.12.9") {
		t.Errorf("the review goes back to the old pin:\n%s", rows)
	}
}

// An install that brings in a pinned pick as a dependency clears that pick's
// pin too, so the next review does not go back to the old pin (SPEC 9.14).
func TestInstalledDependencyClearsThePin(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("flib", "0.12.9")
	g.portal.AddZip("flib", "0.12.10")
	g.portal.AddZip("krastorio", "1.0.0", "flib")
	id := g.world20("Base")
	g.pick(id, "flib")
	if err := g.store.SetModPlanVersions(context.Background(), id, map[string]string{"flib": "0.12.9"}); err != nil {
		t.Fatal(err)
	}
	plan := modsPath(id) + "/plan"
	_, body := g.getStatus(plan + "?kind=install&name=krastorio")
	g.wantRedirectTo(PathServerResult, g.post(plan, planValues(t, body)))
	if err := g.waitResult(id, game.AuditMods); err != nil {
		t.Fatal(err)
	}
	if !g.hasFile(id, "flib_0.12.10.zip") {
		t.Fatal("the install did not bring in flib 0.12.10")
	}
	if got := g.pinOf(id, "flib"); got != "" {
		t.Errorf("flib still pinned to %q after the install brought it in", got)
	}
}

// A version changed by hand on the Mods tab clears that mod's saved pin too
// (SPEC 9.14).
func TestChangeVersionClearsThePin(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-b", "1.0.0")
	g.portal.AddZip("ver-b", "1.1.0")
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base", "ver-b_1.0.0")
	g.pick(id, "ver-b", "alpha")
	if err := g.store.SetModPlanVersions(context.Background(), id, map[string]string{"ver-b": "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	plan := modsPath(id) + "/plan"
	_, body := g.getStatus(plan + "?kind=update&name=ver-b&version-ver-b=1.1.0")
	g.wantRedirectTo(PathServerResult, g.post(plan, withVersions(planValues(t, body), body)))
	if err := g.waitResult(id, game.AuditMods); err != nil {
		t.Fatal(err)
	}
	if !g.hasFile(id, "ver-b_1.1.0.zip") {
		t.Fatal("the version did not change")
	}
	if got := g.pinOf(id, "ver-b"); got != "" {
		t.Errorf("ver-b still pinned to %q after the change", got)
	}
	_, body = g.getStatus(kindPlanPath(id, mods.KindInstall, ""))
	if rows := planRows(body); strings.Contains(rows, "1.1.0 to 1.0.0") {
		t.Errorf("the review goes back to the old pin:\n%s", rows)
	}
}

// A favorite's review reads the world's saved picks, not the favorite file:
// a version chosen there is still chosen when the same ?favorite= address
// opens again, a redraw keeps it, and a favorite mod that is not a pick is
// not listed (SPEC 5.12, 9.14).
func TestFavoriteReviewReadsTheSavedPicks(t *testing.T) {
	g := newModsRig(t, true)
	favID, names := g.bigFavorite(2)
	mod := names[0]
	g.portal.AddZip(mod, "1.1.0")
	id := g.world20("From fav")
	g.pick(id, mod)
	if err := g.store.SetModPlanVersions(context.Background(), id, map[string]string{mod: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	review := planPath(id, url.Values{favoriteQuery: {favID}})
	code, body := g.getStatus(review)
	if code != http.StatusOK {
		t.Fatalf("review %d\n%.2000s", code, body)
	}
	wantIn(t, "first", body, `<option value="1.0.0" selected>`)
	if strings.Contains(body, names[1]) {
		t.Error("a favorite mod that is not a pick is listed")
	}
	v := planValues(t, body)
	v.Set(versionPrefix+mod, "1.1.0")
	if rec := g.harness.post(modsPath(id)+"/plan/redraw", v, withCookie(g.cookie)); rec.Code != http.StatusSeeOther {
		t.Fatalf("redraw: %d", rec.Code)
	}
	// Back to the same address, as through the browser's history.
	_, body = g.getStatus(review)
	wantIn(t, "again", body, `<option value="1.1.0" selected>`)
	v = withVersions(planValues(t, body), body)
	if rec := g.harness.post(modsPath(id)+"/plan/redraw", v, withCookie(g.cookie)); rec.Code != http.StatusSeeOther {
		t.Fatalf("redraw again: %d", rec.Code)
	}
	if got := g.pinOf(id, mod); got != "1.1.0" {
		t.Errorf("pinned to %q after the redraw, want 1.1.0", got)
	}
}
