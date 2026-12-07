package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// loadPlain follows a post's 303 as a browser does over plain HTTP to a
// host that is not localhost: no Sec-Fetch-Site, and, without script, no
// HX-Request.
func (g *modsRig) loadPlain(t *testing.T, code int, loc string) (int, string) {
	t.Helper()
	if code != http.StatusSeeOther || !strings.HasPrefix(loc, PathWorlds+"/") {
		t.Fatalf("post answered %d to %q, want a 303 into a world", code, loc)
	}
	rec := g.harness.get(loc, withCookie(g.cookie))
	return rec.Code, rec.Body.String()
}

// wantPlan fails unless body is the plan worked out, not its button.
func wantPlan(t *testing.T, what string, code int, body string) {
	t.Helper()
	if code != http.StatusOK || !strings.Contains(body, `id="mod-plan"`) || strings.Contains(body, `id="plan-ask"`) {
		t.Errorf("%s: %d, want the plan, not its button\n%.3000s", what, code, body)
	}
}

// SPEC 14.10: step 1's post has passed the cross-origin check, so the plan
// of a favorite's mods it sends the person to opens at once over plain
// HTTP, from the first send and from the same form sent again.
func TestStepOneFavoriteLandsOnThePlanOverPlainHTTP(t *testing.T) {
	g := newModsRig(t, true)
	favID, names := g.bigFavorite(2)
	token := stepOneTokenOf(t, g.harness.get(PathGenerate, withCookie(g.cookie)).Body.String())
	form := generateForm("name", "From fav", "favorite", favID, "game_version_typed", v20, "space_age", "", "step_one", token)
	for _, send := range []string{"first", "again"} {
		rec := g.postLong(PathGenerate, form, g.cookie)
		code, body := g.loadPlain(t, rec.Code, rec.Header().Get("Location"))
		wantPlan(t, send, code, body)
		wantIn(t, send, body, names[0], names[1])
		if send == "first" {
			wantIn(t, send, body, "Generated From fav from the favorite.")
		}
	}
}

// SPEC 5.5, 9.8, 14.10: an uploaded save that used mods lands on the plan
// that matches them over plain HTTP, with the import's Done toast.
func TestImportUploadLandsOnTheMatchOverPlainHTTP(t *testing.T) {
	g := newModsRig(t, true)
	rec := g.postImportUpload(g.cookie, map[string]string{"name": "Modded"}, "a.zip", fixtureBytes(t, "2.1.24-space-age-testmod.zip"))
	code, body := g.loadPlain(t, rec.Code, rec.Header().Get("Location"))
	wantPlan(t, "import", code, body)
	wantIn(t, "import", body, `data-drop="`+importedQuery+`"`, "Imported Modded.", "foreman-test")
}

// SPEC 14.7, 14.10: a plan address with no Sec-Fetch-Site passes without
// HX-Request only when it names a draft of the signed-in user for that
// world, which another site's page cannot know. Another user's draft, a
// made-up one, another world's, or the user's own draft on a request a
// browser marks cross-site gets the button, asks the portal nothing and
// keeps no draft.
func TestPlanAddressPassesOnlyWithTheUsersOwnDraft(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	a, b := g.world20("Alpha"), g.world20("Beta")
	srv := g.h.(*Handler).srv
	own := func(id string) string {
		t.Helper()
		q := url.Values{"kind": {"install"}, "name": {"alpha"}}.Encode()
		rec := g.harness.post(worldURL(PathModPlanOpen, id), url.Values{"q": {q}}, withCookie(g.cookie), withHeader("Origin", "http://example.com"))
		token := planValues(t, rec.Body.String()).Get(draftField)
		if token == "" {
			t.Fatalf("no draft in\n%s", rec.Body.String())
		}
		return token
	}
	f := newInstallForm()
	f.Names = []string{"alpha"}
	cases := []struct {
		name, token string
		header      http.Header
	}{
		{"another user's draft", srv.drafts.keep("", 1<<40, a, f), http.Header{}},
		{"a made-up draft", newToken(), http.Header{}},
		{"another world's draft", own(b), http.Header{}},
		{"own draft, cross-site", own(a), http.Header{"Sec-Fetch-Site": {"cross-site"}}},
		{"own draft, same-site", own(a), http.Header{"Sec-Fetch-Site": {"same-site"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			calls, drafts := g.portal.FullCalls("alpha"), g.draftCount()
			c.header.Set("Cookie", g.cookie.String())
			rep := g.do(http.MethodGet, draftPath(a, c.token), nil, c.header)
			if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `id="plan-ask">Show the plan</button>`) {
				t.Errorf("%d, want the page with the button\n%.3000s", rep.StatusCode, rep.body)
			}
			if n, d := g.portal.FullCalls("alpha")-calls, g.draftCount()-drafts; n != 0 || d != 0 {
				t.Errorf("asked the portal %d times and kept %d new drafts, want none", n, d)
			}
		})
	}
	// The user's own draft for this world, kept by a post that sends the
	// person on to the plan, opens with no Sec-Fetch-Site.
	pressed := own(a)
	me := store.User{ID: g.draftOf(t, pressed).user}
	rep := g.do(http.MethodGet, srv.keptPlanPath(context.Background(), me, a, url.Values{"kind": {"install"}, "name": {"alpha"}}), nil, http.Header{"Cookie": {g.cookie.String()}})
	wantPlan(t, "own draft", rep.StatusCode, rep.body)
	// A draft the plan's own page kept, as its button's post did, was never
	// handed on by a 303, so its address alone opens nothing.
	rep = g.do(http.MethodGet, draftPath(a, pressed), nil, http.Header{"Cookie": {g.cookie.String()}})
	if !strings.Contains(rep.body, `id="plan-ask">Show the plan</button>`) {
		t.Errorf("a draft no post handed on opened the plan\n%.3000s", rep.body)
	}
}

// SPEC 14.10: the review's own redraw, posted without script, lands on
// the plan over plain HTTP, and each redraw hands the draft on afresh.
func TestRedrawWithoutScriptLandsOnThePlanOverPlainHTTP(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("gone-one", "2.0.0")
	id := g.world20("Base", "gone-one_1.0.0")
	rec := g.harness.post(goneUpdatePath(id), url.Values{}, withCookie(g.cookie))
	_, body := g.loadPlain(t, rec.Code, rec.Header().Get("Location"))
	for _, send := range []string{"first", "again"} {
		rec = g.harness.post(ModPlanPage{World: world.Summary{ID: id}}.RedrawPath(), planValues(t, body), withCookie(g.cookie))
		var code int
		code, body = g.loadPlain(t, rec.Code, rec.Header().Get("Location"))
		wantPlan(t, send, code, body)
	}
}

// SPEC 14.10: a draft's token lets a load past the button only once, on
// the load that follows Foreman's own 303. The same address loaded again
// without the headers, as from history, a pasted link or another site,
// gets the button and asks the portal nothing.
func TestDraftAddressOpensThePlanOnlyOnce(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("gone-one", "2.0.0")
	id := g.world20("Base", "gone-one_1.0.0")
	rec := g.harness.post(goneUpdatePath(id), url.Values{}, withCookie(g.cookie))
	loc := rec.Header().Get("Location")
	code, body := g.loadPlain(t, rec.Code, loc)
	wantPlan(t, "first load", code, body)
	calls, drafts := g.portal.FullCalls("gone-one"), g.draftCount()
	again := g.harness.get(loc, withCookie(g.cookie))
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `id="plan-ask">Show the plan</button>`) {
		t.Errorf("second load: %d, want the page with the button\n%.3000s", again.Code, again.Body.String())
	}
	if n, d := g.portal.FullCalls("gone-one")-calls, g.draftCount()-drafts; n != 0 || d != 0 {
		t.Errorf("second load asked the portal %d times and kept %d new drafts, want none", n, d)
	}
}

// SPEC 14.10: a first load that passes by its headers, as htmx's does,
// spends the draft's pass too, so a later plain load of the address that
// htmx put in the bar gets the button.
func TestDraftPassIsSpentByAProvenLoad(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("gone-one", "2.0.0")
	id := g.world20("Base", "gone-one_1.0.0")
	rec := g.harness.post(goneUpdatePath(id), url.Values{}, withCookie(g.cookie))
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("post answered %d, want 303", rec.Code)
	}
	first := g.do(http.MethodGet, loc, nil, http.Header{"Cookie": {g.cookie.String()}, "Hx-Request": {"true"}})
	wantPlan(t, "htmx load", first.StatusCode, first.body)
	again := g.harness.get(loc, withCookie(g.cookie))
	if !strings.Contains(again.Body.String(), `id="plan-ask">Show the plan</button>`) {
		t.Errorf("plain load after an htmx one opened the plan\n%.3000s", again.Body.String())
	}
}

// draftOf is a copy of the draft kept under token.
func (g *modsRig) draftOf(t *testing.T, token string) planDraft {
	t.Helper()
	d := g.h.(*Handler).srv.drafts
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.byKey[token]
	if !ok {
		t.Fatalf("no draft %q", token)
	}
	c := *e
	c.form = e.form.clone()
	return c
}

// SPEC 14.10: the load the token lets through reads the draft and changes
// nothing: a change asked for in its address is not made, and the draft
// keeps its expiry, so a leaked address can neither alter a draft nor keep
// it alive. The plan still shows.
func TestDraftPassChangesNothing(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("gone-one", "2.0.0")
	id := g.world20("Base", "gone-one_1.0.0")
	rec := g.harness.post(goneUpdatePath(id), url.Values{}, withCookie(g.cookie))
	loc := rec.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get(draftField)
	before, drafts := g.draftOf(t, token), g.draftCount()
	g.clock.Advance(time.Hour)
	code, body := g.loadPlain(t, rec.Code, loc+"&removed=gone-one")
	wantPlan(t, "first load", code, body)
	after := g.draftOf(t, token)
	if !slices.Equal(after.form.Names, []string{"gone-one"}) || len(after.form.Dropped) != 0 {
		t.Errorf("draft names %v, dropped %v; want it unchanged", after.form.Names, after.form.Dropped)
	}
	if !after.expires.Equal(before.expires) {
		t.Errorf("expiry moved from %v to %v", before.expires, after.expires)
	}
	if d := g.draftCount() - drafts; d != 0 {
		t.Errorf("kept %d new drafts, want none", d)
	}
}
