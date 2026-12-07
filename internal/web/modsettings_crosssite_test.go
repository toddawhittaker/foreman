package web

import (
	"context"
	"html"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 14.3, 14.7: reading the mod settings form can start a game run, so
// another site's page may not make a signed-in browser open the editor,
// nor step 3 of the guided Generate. The refusal starts no run, says why,
// and offers this site's own link to try again. The check is an allow-list,
// so a Sec-Fetch-Site value no browser sends today is refused too.
func TestModSettingsRefuseAnotherSite(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Base", "fmtest_1.0.0")
	flow := g.flowWorld()
	runs := countSettingRuns(t, g, id, flow)
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		for _, site := range []string{"cross-site", "same-site", "cross-origin-someday"} {
			rep := g.do(http.MethodGet, p, nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {site}})
			if rep.StatusCode != http.StatusForbidden {
				t.Errorf("%s from %s: %d, want 403", p, site, rep.StatusCode)
			}
			body := html.UnescapeString(rep.body)
			if !strings.Contains(body, `href="`+p+`"`) {
				t.Errorf("%s from %s offers no link to try again:\n%s", p, site, rep.body)
			}
			// After a sign-in through another site the admin lands here, so
			// the refusal says why one more click is needed.
			if !strings.Contains(body, "one more click") {
				t.Errorf("%s from %s does not say why:\n%s", p, site, rep.body)
			}
		}
		// A browser sends no Sec-Fetch-Site over plain HTTP, so there a
		// request without it may be another site's navigation: the page
		// comes without the script's load, with a button that posts instead.
		rep := g.do(http.MethodGet, p, nil, http.Header{"Cookie": {g.cookie.String()}})
		if rep.StatusCode != http.StatusOK || strings.Contains(rep.body, "hx-trigger") ||
			!strings.Contains(rep.body, `<form method="post" action="`+p+`/form"><button type="submit" id="mod-settings-wait">`) {
			t.Errorf("%s with no Sec-Fetch-Site: %d, want the page with a button to read the form\n%s", p, rep.StatusCode, rep.body)
		}
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("requests that may be another site's read the definitions %d times", n)
	}
	// A typed address or a bookmark shows the page with the script's load,
	// which posts.
	rep := g.do(http.MethodGet, modSettingsEditPath(id), nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"none"}})
	if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `hx-post="`+modSettingsEditPath(id)+`/form" hx-trigger="load"`) {
		t.Errorf("a typed address: %d\n%s", rep.StatusCode, rep.body)
	}
}

// countSettingRuns counts the reads of the setting definitions, each of
// which can be a game run, for two worlds with a settings file.
func countSettingRuns(t *testing.T, g *modsRig, ids ...string) *atomic.Int32 {
	t.Helper()
	defs := fmtestSettingDefs(t)
	var runs atomic.Int32
	old := modSettingDefs
	modSettingDefs = func(*game.Controller, context.Context, string) (*game.ModSettingDefs, error) {
		runs.Add(1)
		return defs, nil
	}
	t.Cleanup(func() { modSettingDefs = old })
	for _, id := range ids {
		g.writeSettingsFile(id, gameFile(t, "2.0.77"))
	}
	return &runs
}

// SPEC 14.7, 17.19: a GET never reads the mod settings form, since the read
// can start a game run: not the page, not the old no-script address with
// wait, and not where the form is read, whoever asks, the page's own script
// included. That address sends a navigation to the page. The script's post
// gets the form part, and the button's post the page with the form.
func TestModSettingsNoGetStartsARun(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Base", "fmtest_1.0.0")
	flow := g.flowWorld()
	runs := countSettingRuns(t, g, id, flow)
	cookie := g.cookie.String()
	headers := []http.Header{
		{"Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}}, {"HX-Request": {"true"}},
		{"Sec-Fetch-Site": {"same-origin"}}, {"Sec-Fetch-Site": {"none"}}, {"Sec-Fetch-Site": {"cross-site"}, "HX-Request": {"true"}}, {},
	}
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		for _, h := range headers {
			h = h.Clone()
			h.Set("Cookie", cookie)
			g.wantRedirectTo(p, g.do(http.MethodGet, p+"/form", nil, h))
			g.do(http.MethodGet, p+"?wait=1", nil, h)
		}
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("a GET read the definitions %d times", n)
	}
	for i, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		rep := g.do(http.MethodPost, p+"/form", nil, http.Header{"Cookie": {cookie}, "Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}})
		if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, "Startup integer") || strings.Contains(rep.body, "<html") || runs.Load() != int32(i+1) {
			t.Errorf("the script's post to %s: %d, %d runs, want the form part\n%s", p, rep.StatusCode, runs.Load(), rep.body)
		}
	}
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		rep := g.readFirst(p)
		if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, "Startup integer") || !strings.Contains(rep.body, "<html") {
			t.Errorf("the button's post to %s: %d\n%s", p, rep.StatusCode, rep.body)
		}
	}
}

// SPEC 5.6, 14.3, 14.7: step 4 of the guided Generate reads the world's
// planet list, which can start a game run, so a request that may be
// another site's gets the page with a button that posts for the form
// instead of the script's load.
func TestNewMapRefusesAnotherSite(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Bare")
	g.makeNewMap(id)
	runs := countCatalogueRuns(t)
	page := newMapPath(id)
	button := `<form method="post" action="` + page + `/form"><button type="submit" id="newmap-wait">`
	for _, h := range []http.Header{{"Sec-Fetch-Site": {"cross-site"}}, {"Sec-Fetch-Site": {"same-site"}}, {}} {
		h.Set("Cookie", g.cookie.String())
		rep := g.do(http.MethodGet, page, nil, h)
		if rep.StatusCode != http.StatusOK || strings.Contains(rep.body, "hx-trigger") || strings.Contains(rep.body, "http-equiv") ||
			strings.Contains(rep.body, `id="generate-form"`) || !strings.Contains(rep.body, button) {
			t.Errorf("%s with %v: %d, want the page with a button to read the form\n%s", page, h, rep.StatusCode, rep.body)
		}
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("requests that may be another site's read the planet list %d times", n)
	}
	// A typed address or a bookmark loads the form after the page, by a post.
	rep := g.do(http.MethodGet, page, nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"none"}})
	if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `hx-post="`+page+`/form" hx-trigger="load"`) || !strings.Contains(rep.body, button) {
		t.Errorf("a typed address: %d\n%s", rep.StatusCode, rep.body)
	}
	// The script and the button keep step 3's skip note.
	skipped := skippedPath(id)
	if rep := g.do(http.MethodGet, skipped, nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"none"}}); !strings.Contains(rep.body, `hx-post="`+page+`/form?skipped=1"`) || !strings.Contains(rep.body, `action="`+page+`/form?skipped=1"`) {
		t.Errorf("the skipped page's load and button:\n%s", rep.body)
	}
	if rep := g.do(http.MethodPost, page+"/form?skipped=1", nil, http.Header{"Cookie": {g.cookie.String()}}); !strings.Contains(rep.body, `id="newmap-skipped"`) {
		t.Errorf("the skipped page's post has no skip note:\n%s", rep.body)
	}
}

// countCatalogueRuns counts the reads of a world's planet list, each of
// which can be a game run.
func countCatalogueRuns(t *testing.T) *atomic.Int32 {
	t.Helper()
	var runs atomic.Int32
	old := worldCatalogue
	worldCatalogue = func(*server, context.Context, world.Summary, i18n.Locale) (mapgen.Catalogue, error) {
		runs.Add(1)
		return mapgen.Builtin("2.0", true), nil
	}
	t.Cleanup(func() { worldCatalogue = old })
	return &runs
}

// SPEC 5.6, 14.7, 17.19: a GET never reads step 4's form, since the read
// waits for the planet list, which can start a game run: not the page, not
// the old no-script address with wait, not where the form is read, whoever
// asks. The script's post and the button's post read it.
func TestNewMapNoGetStartsARun(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Bare")
	g.makeNewMap(id)
	runs := countCatalogueRuns(t)
	page := newMapPath(id)
	for _, h := range []http.Header{{"Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}}, {"HX-Request": {"true"}}, {"Sec-Fetch-Site": {"none"}}, {"Sec-Fetch-Site": {"same-origin"}}, {}} {
		h.Set("Cookie", g.cookie.String())
		for _, p := range []string{page, page + "?wait=1", skippedPath(id) + "&wait=1"} {
			rep := g.do(http.MethodGet, p, nil, h)
			if rep.StatusCode != http.StatusOK || strings.Contains(rep.body, `id="generate-form"`) {
				t.Errorf("GET %s with %v: %d, want the page without its form", p, h, rep.StatusCode)
			}
		}
		g.wantRedirectTo(page, g.do(http.MethodGet, page+"/form", nil, h))
		g.wantRedirectTo(skippedPath(id), g.do(http.MethodGet, page+"/form?skipped=1", nil, h))
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("a GET read the planet list %d times", n)
	}
	for i, h := range []http.Header{{"Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}}, {}} {
		h.Set("Cookie", g.cookie.String())
		rep := g.do(http.MethodPost, page+"/form", nil, h)
		if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `id="generate-form"`) || runs.Load() != int32(i+1) {
			t.Errorf("a post with %v: %d, %d runs\n%s", h, rep.StatusCode, runs.Load(), rep.body)
		}
	}
}
