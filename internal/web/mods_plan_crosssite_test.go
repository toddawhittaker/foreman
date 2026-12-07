package web

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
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
					!strings.Contains(rep.body, `<form method="post" action="`+worldURL(PathModPlanOpen, id)+`" hx-post="`+worldURL(PathModPlanOpen, id)+`"`) ||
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
	// A post with no address, or a well-formed one too long to have come
	// from the page, is a bad request and asks nothing.
	before, drafts := g.portal.FullCalls("alpha"), g.draftCount()
	for _, v := range []string{"", longPlanQuery()} {
		if rec := g.harness.post(open, url.Values{"q": {v}}, withCookie(g.cookie), withHeader("Origin", "http://example.com")); rec.Code != http.StatusBadRequest {
			t.Errorf("q of %d bytes: %d, want 400", len(v), rec.Code)
		}
	}
	if g.portal.FullCalls("alpha") != before || g.draftCount() != drafts {
		t.Error("a bad post asked the portal or kept a draft")
	}
}

// longPlanQuery is a well-formed plan address query over maxAddress bytes.
func longPlanQuery() string {
	q := url.Values{"kind": {"install"}, "name": {strings.Repeat("a", maxAddress)}}.Encode()
	if len(q) <= maxAddress {
		panic("not long enough")
	}
	return q
}

// An address the button could not post, empty or too long, gets the 400
// page, not a page that asks for a press it has no button for.
func TestPlanPageWithNothingToPostIsABadRequest(t *testing.T) {
	g := newModsRig(t, true)
	id := g.world20("Base")
	for _, q := range []string{"", longPlanQuery()} {
		rec := g.harness.get(worldURL(PathModPlan, id)+"?"+q, withCookie(g.cookie))
		if body := rec.Body.String(); rec.Code != http.StatusBadRequest || strings.Contains(body, "Show the plan") || strings.Contains(body, "could not tell") {
			t.Errorf("query of %d bytes: %d\n%s", len(q), rec.Code, body)
		}
	}
	if g.draftCount() != 0 {
		t.Error("a bad request kept a draft")
	}
}

// SPEC 14.10: the button's post draws the plan its address asks for, the
// same one a same-origin load of that address draws, for each kind of
// link: a kind and name, a draft with one change, a version, and the
// one-time "imported" and "generated" notes.
func TestPlanPageButtonDrawsTheSamePlan(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	g.portal.AddZip("alpha", "1.1.0")
	g.portal.AddZip("beta", "1.0.0")
	id := g.world20("Base", "beta_1.0.0")
	_, first := g.getStatus(kindPlanPath(id, mods.KindInstall, "alpha"))
	token := planValues(t, first).Get(draftField)
	cases := map[string]url.Values{
		"kind and name": {"kind": {"install"}, "name": {"alpha"}},
		"draft":         {draftField: {token}, "removed": {"alpha"}},
		"version":       {"kind": {"install"}, "name": {"alpha"}, versionPrefix + "alpha": {"1.0.0"}},
		"imported":      {"kind": {"sync"}, importedQuery: {"1"}},
		"generated":     {"kind": {"install"}, "name": {"alpha"}, generatedQuery: {"1"}},
		"remove":        {"kind": {"remove"}, "name": {"beta"}},
	}
	// The plan as drawn, with its draft's token, new for each request, put
	// aside, and the toasts' words.
	draftRe := regexp.MustCompile(`draft(=|" value=")[A-Za-z0-9_-]+`)
	plan := func(body string) string {
		return draftRe.ReplaceAllString(between(body, `id="mod-plan"`, `id="toasts"`), "draft") + "|" + toastTexts(body)
	}
	for name, q := range cases {
		code, get := g.getStatus(planPath(id, q))
		rec := g.harness.post(worldURL(PathModPlanOpen, id), url.Values{"q": {q.Encode()}}, withCookie(g.cookie), withHeader("Origin", "http://example.com"))
		if rec.Code != code || !strings.Contains(get, `id="mod-plan"`) || strings.Contains(get, `id="plan-ask"`) {
			t.Errorf("%s: post %d, get %d, want both the plan", name, rec.Code, code)
		}
		if a, b := plan(get), plan(rec.Body.String()); a != b {
			t.Errorf("%s: the post's plan differs from the load's\nload: %s\npost: %s", name, a, b)
		}
	}
}

// toastTexts is the words of a page's toasts, in order.
func toastTexts(body string) string {
	var out []string
	for _, m := range regexp.MustCompile(`class="toast__text"[^>]*>([^<]*)`).FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return strings.Join(out, "/")
}

// With script the button posts in place: the answer is 200 even with a
// conflict, and it puts the plan's own address in the bar, so a reload
// asks for the plan again. A load of the button's own address, as a
// bookmark of the page it drew without script, goes to the Mods tab.
func TestPlanPageButtonLeavesThePlanAddress(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base")
	open := worldURL(PathModPlanOpen, id)
	rec := g.harness.post(open, url.Values{"q": {"kind=install&name=alpha"}}, withCookie(g.cookie), withHeader("Origin", "http://example.com"),
		withHeader("HX-Request", "true"), withHeader("HX-Target", "main"), withHeader("HX-Current-URL", "http://example.com"+kindPlanPath(id, mods.KindInstall, "alpha")))
	to := rec.Header().Get("HX-Replace-Url")
	if rec.Code != http.StatusOK || !strings.HasPrefix(to, worldURL(PathModPlan, id)+"?draft=") {
		t.Fatalf("%d, HX-Replace-Url %q", rec.Code, to)
	}
	if !strings.Contains(rec.Body.String(), `<h1 tabindex="-1" autofocus>`) {
		t.Error("the plan the button brings in does not move focus to its heading")
	}
	get := g.harness.get(open, withCookie(g.cookie))
	if get.Code != http.StatusSeeOther || get.Header().Get("Location") != modsPath(id) {
		t.Errorf("a load of the button's address: %d to %q", get.Code, get.Header().Get("Location"))
	}
}
