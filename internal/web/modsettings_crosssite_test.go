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
// another site's page may not make a signed-in browser open the editor or
// its form part, nor step 3 of the guided Generate. The refusal starts no
// run, says why, and offers this site's own link to try again, which does.
func TestModSettingsRefuseAnotherSite(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Base", "fmtest_1.0.0")
	flow := g.flowWorld()
	defs := fmtestSettingDefs(t)
	var runs atomic.Int32
	old := modSettingDefs
	modSettingDefs = func(*game.Controller, context.Context, string) (*game.ModSettingDefs, error) {
		runs.Add(1)
		return defs, nil
	}
	t.Cleanup(func() { modSettingDefs = old })
	g.writeSettingsFile(id, gameFile(t, "2.0.77"))
	g.writeSettingsFile(flow, gameFile(t, "2.0.77"))

	// The pages, and the form parts as a script on another site would ask
	// for them; a navigation to a form part goes to its page.
	reqs := []struct {
		path string
		hx   bool
	}{
		{modSettingsEditPath(id), false}, {modSettingsEditPath(id) + "/form", true},
		{flowModSettingsPath(flow), false}, {flowModSettingsPath(flow) + "/form", true},
	}
	for _, q := range reqs {
		p := q.path
		for _, site := range []string{"cross-site", "same-site"} {
			h := http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {site}}
			if q.hx {
				h.Set("HX-Request", "true")
			}
			rep := g.do(http.MethodGet, p, nil, h)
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
	}
	// A browser sends no Sec-Fetch-Site over plain HTTP, so there a
	// request without it may be another site's navigation: the form part
	// is read only when the page's own script asks for it, and the page
	// comes without the script's load, with a button that posts instead.
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		for _, site := range []string{"", "cross-site"} {
			h := http.Header{"Cookie": {g.cookie.String()}}
			if site != "" {
				h.Set("Sec-Fetch-Site", site)
			}
			g.wantRedirectTo(p, g.do(http.MethodGet, p+"/form", nil, h))
		}
	}
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		rep := g.do(http.MethodGet, p, nil, http.Header{"Cookie": {g.cookie.String()}})
		if rep.StatusCode != http.StatusOK || strings.Contains(rep.body, "hx-trigger") ||
			!strings.Contains(rep.body, `<form method="post" action="`+p+`/form"><button type="submit" id="mod-settings-wait">`) {
			t.Errorf("%s with no Sec-Fetch-Site: %d, want the page with a button to read the form\n%s", p, rep.StatusCode, rep.body)
		}
		// The old way without script, a GET with wait, starts nothing.
		g.do(http.MethodGet, p+"?wait=1", nil, http.Header{"Cookie": {g.cookie.String()}})
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("requests that may be another site's read the definitions %d times", n)
	}

	// This site's own requests read the form: the script's, over HTTPS or
	// plain HTTP, and the button's post.
	for i, h := range []http.Header{{"Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}}, {"HX-Request": {"true"}}} {
		h.Set("Cookie", g.cookie.String())
		if rep := g.do(http.MethodGet, modSettingsEditPath(id)+"/form", nil, h); rep.StatusCode != http.StatusOK || runs.Load() != int32(i+1) {
			t.Errorf("this site's own request %v: %d, %d runs", h, rep.StatusCode, runs.Load())
		}
	}
	// A navigation to the form part, such as the language menu's way back
	// from the page the button's post answered, goes to the page.
	if rep := g.do(http.MethodGet, modSettingsEditPath(id)+"/form", nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"same-origin"}}); rep.StatusCode != http.StatusSeeOther {
		t.Errorf("a navigation to the form part: %d, want 303", rep.StatusCode)
	}
	// A typed address or a bookmark shows the page with the script's load.
	rep := g.do(http.MethodGet, modSettingsEditPath(id), nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"none"}})
	if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `hx-trigger="load"`) {
		t.Errorf("a typed address: %d\n%s", rep.StatusCode, rep.body)
	}
	for _, p := range []string{modSettingsEditPath(id), flowModSettingsPath(flow)} {
		rep := g.readFirst(p)
		if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, "Startup integer") {
			t.Errorf("the button's post to %s: %d\n%s", p, rep.StatusCode, rep.body)
		}
	}
}

// SPEC 5.6, 14.3, 14.7: step 4 of the guided Generate reads the world's
// planet list, which can start a game run, so a request that may be
// another site's starts none. It gets the page with a button that posts
// for the form instead of the script's load; this site's own requests,
// the script's and the button's post, read the list.
func TestNewMapRefusesAnotherSite(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Bare")
	g.makeNewMap(id)
	var runs atomic.Int32
	old := worldCatalogue
	worldCatalogue = func(*server, context.Context, world.Summary, i18n.Locale) (mapgen.Catalogue, error) {
		runs.Add(1)
		return mapgen.Builtin("2.0", true), nil
	}
	t.Cleanup(func() { worldCatalogue = old })

	page, wait := newMapPath(id), newMapPath(id)+"?"+newMapWaitQuery+"=1"
	button := `<form method="post" action="` + page + `/form"><button type="submit" id="newmap-wait">`
	for _, h := range []http.Header{{"Sec-Fetch-Site": {"cross-site"}}, {"Sec-Fetch-Site": {"same-site"}}, {}} {
		h.Set("Cookie", g.cookie.String())
		for _, p := range []string{page, wait} {
			rep := g.do(http.MethodGet, p, nil, h)
			if rep.StatusCode != http.StatusOK || strings.Contains(rep.body, "hx-trigger") || strings.Contains(rep.body, "http-equiv") ||
				strings.Contains(rep.body, `id="generate-form"`) || !strings.Contains(rep.body, button) {
				t.Errorf("%s with %v: %d, want the page with a button to read the form\n%s", p, h, rep.StatusCode, rep.body)
			}
		}
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("requests that may be another site's read the planet list %d times", n)
	}

	// A typed address or a bookmark loads the form after the page.
	rep := g.do(http.MethodGet, page, nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"none"}})
	if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `hx-get="`+wait+`" hx-trigger="load"`) || !strings.Contains(rep.body, button) {
		t.Errorf("a typed address: %d\n%s", rep.StatusCode, rep.body)
	}
	for i, h := range []http.Header{{"Sec-Fetch-Site": {"same-origin"}, "HX-Request": {"true"}}, {"HX-Request": {"true"}}, {"Sec-Fetch-Site": {"none"}}} {
		h.Set("Cookie", g.cookie.String())
		if rep := g.do(http.MethodGet, wait, nil, h); rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `id="generate-form"`) || runs.Load() != int32(i+1) {
			t.Errorf("this site's own request %v: %d, %d runs", h, rep.StatusCode, runs.Load())
		}
	}
	rep = g.do(http.MethodPost, page+"/form", nil, http.Header{"Cookie": {g.cookie.String()}})
	if rep.StatusCode != http.StatusOK || !strings.Contains(rep.body, `id="generate-form"`) || runs.Load() != 4 {
		t.Errorf("the button's post: %d, %d runs\n%s", rep.StatusCode, runs.Load(), rep.body)
	}
	// The button keeps step 3's skip note, and a navigation to where it
	// posts, such as the language menu's, goes to the page.
	skipped := skippedPath(id)
	if rep := g.do(http.MethodGet, skipped, nil, http.Header{"Cookie": {g.cookie.String()}}); !strings.Contains(rep.body, `action="`+page+`/form?skipped=1"`) {
		t.Errorf("the skipped page's button:\n%s", rep.body)
	}
	if rep := g.do(http.MethodPost, page+"/form?skipped=1", nil, http.Header{"Cookie": {g.cookie.String()}}); !strings.Contains(rep.body, `id="newmap-skipped"`) {
		t.Errorf("the skipped page's post has no skip note:\n%s", rep.body)
	}
	g.wantRedirectTo(page, g.do(http.MethodGet, page+"/form", nil, http.Header{"Cookie": {g.cookie.String()}}))
	g.wantRedirectTo(skipped, g.do(http.MethodGet, page+"/form?skipped=1", nil, http.Header{"Cookie": {g.cookie.String()}}))
	if n := runs.Load(); n != 5 {
		t.Errorf("%d runs, want 5", n)
	}
}
