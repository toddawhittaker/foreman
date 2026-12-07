package web

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/mods"
)

// draftCount is how many review page drafts the server keeps.
func (g *modsRig) draftCount() int {
	d := g.h.(*Handler).srv.drafts
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.byKey)
}

// SPEC 14.7, 14.10: a plan asks the mod portal about every mod it names and
// keeps a draft, so the review page works one out only for a request
// another site's page cannot make: Sec-Fetch-Site of same-origin or none,
// or, as a browser sends no Sec-Fetch-Site over plain HTTP, HX-Request,
// which only Foreman's own script sends. Any other request gets the page
// with a button, asks the portal nothing and keeps no draft.
func TestPlanPageWorksOutAPlanOnlyForThisSite(t *testing.T) {
	path := func(id string) string { return kindPlanPath(id, mods.KindInstall, "alpha") }
	cases := []struct {
		name   string
		header http.Header
		plan   bool
	}{
		{"same-origin", http.Header{"Sec-Fetch-Site": {"same-origin"}}, true},
		{"none", http.Header{"Sec-Fetch-Site": {"none"}}, true},
		{"no header with HX-Request", http.Header{"HX-Request": {"true"}}, true},
		{"no header", http.Header{}, false},
		{"cross-site", http.Header{"Sec-Fetch-Site": {"cross-site"}}, false},
		{"same-site", http.Header{"Sec-Fetch-Site": {"same-site"}}, false},
		{"cross-site with HX-Request", http.Header{"Sec-Fetch-Site": {"cross-site"}, "HX-Request": {"true"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newModsRig(t, true)
			g.portal.AddZip("alpha", "1.0.0")
			id := g.world20("Base")
			p := path(id)
			c.header.Set("Cookie", g.cookie.String())
			rep := g.do(http.MethodGet, p, nil, c.header)
			calls, drafts := g.portal.FullCalls("alpha"), g.draftCount()
			if !c.plan {
				if calls != 0 || drafts != 0 {
					t.Errorf("asked the portal %d times and kept %d drafts, want none", calls, drafts)
				}
				q := strings.TrimPrefix(p, worldURL(PathModPlan, id)+"?")
				if rep.StatusCode != http.StatusOK ||
					!strings.Contains(rep.body, `<form method="post" action="`+worldURL(PathModPlanOpen, id)+`">`) ||
					!strings.Contains(rep.body, `<input type="hidden" name="q" value="`+html.EscapeString(q)+`">`) ||
					!strings.Contains(rep.body, `id="plan-ask">Show the plan</button>`) {
					t.Errorf("%d, want the page with a button that posts for the plan\n%s", rep.StatusCode, rep.body)
				}
				if strings.Contains(rep.body, `class="button">Try again`) {
					t.Error("the page offers a link that would land on the same button")
				}
				return
			}
			if rep.StatusCode != http.StatusOK || calls == 0 || drafts != 1 {
				t.Errorf("%d, %d portal calls, %d drafts: want the plan", rep.StatusCode, calls, drafts)
			}
			if strings.Contains(rep.body, `id="plan-ask"`) {
				t.Error("the plan shows the button")
			}
		})
	}
}

// SPEC 14.7: the button posts, so the request it makes is one a browser
// lets through the cross-origin check only from Foreman's own pages; the
// post works the plan out from the address the page was opened at.
func TestPlanPageButtonPostsForThePlan(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base")
	q := url.Values{"kind": {"install"}, "name": {"alpha"}}.Encode()
	open := worldURL(PathModPlanOpen, id)
	form := url.Values{"q": {q}}
	// Another site's post is refused before the handler.
	for _, h := range []func(*http.Request){withHeader("Sec-Fetch-Site", "cross-site"), withHeader("Origin", "http://evil.example")} {
		if rec := g.harness.post(open, form, withCookie(g.cookie), h); rec.Code != http.StatusForbidden {
			t.Errorf("another site's post: %d, want 403", rec.Code)
		}
	}
	if n, d := g.portal.FullCalls("alpha"), g.draftCount(); n != 0 || d != 0 {
		t.Fatalf("a refused post asked the portal %d times and kept %d drafts", n, d)
	}
	// The button's post over plain HTTP: an Origin of this host and no
	// Sec-Fetch-Site.
	rec := g.harness.post(open, form, withCookie(g.cookie), withHeader("Origin", "http://example.com"))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || g.portal.FullCalls("alpha") == 0 || g.draftCount() != 1 || strings.Contains(body, `id="plan-ask"`) {
		t.Fatalf("the button's post: %d, %d drafts\n%s", rec.Code, g.draftCount(), body)
	}
	if !strings.Contains(body, `name="draft" value="`) {
		t.Errorf("the plan carries no draft\n%s", body)
	}
	// A post with no address, or one too long to have come from the page,
	// is a bad request and asks nothing.
	before := g.portal.FullCalls("alpha")
	for _, v := range []string{"", strings.Repeat("a", maxAddress+1)} {
		if rec := g.harness.post(open, url.Values{"q": {v}}, withCookie(g.cookie)); rec.Code != http.StatusBadRequest {
			t.Errorf("q of %d bytes: %d, want 400", len(v), rec.Code)
		}
	}
	if g.portal.FullCalls("alpha") != before {
		t.Error("a bad post asked the portal")
	}
}
