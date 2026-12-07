package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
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
	// The user's own draft for this world, with no Sec-Fetch-Site, opens.
	rep := g.do(http.MethodGet, draftPath(a, own(a)), nil, http.Header{"Cookie": {g.cookie.String()}})
	wantPlan(t, "own draft", rep.StatusCode, rep.body)
}

// SPEC 9.3, 14.10: the update of mods the portal no longer offers, posted
// without script, lands on its plan over plain HTTP too.
func TestGoneUpdateLandsOnThePlanOverPlainHTTP(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("gone-one", "2.0.0")
	id := g.world20("Base", "gone-one_1.0.0")
	rec := g.harness.post(goneUpdatePath(id), url.Values{}, withCookie(g.cookie))
	code, body := g.loadPlain(t, rec.Code, rec.Header().Get("Location"))
	wantPlan(t, "gone", code, body)
	wantIn(t, "gone", body, "gone-one")
}
