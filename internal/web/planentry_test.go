package web

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 14.7, 14.10: over plain HTTP a browser marks no request with
// Sec-Fetch-Site, so the review page works a plan out at once only for an
// htmx request; anything else gets its "Show the plan" button. Foreman's
// own ways into the plan therefore go with htmx when script runs: a link
// asks for the plan with hx-get, draws it as the whole page and puts its
// address in the bar; a post that opens the plan is swapped in place and
// answered with HX-Location, which htmx follows with HX-Request. Without
// script each is still a plain link or post.

var entryTagRe = regexp.MustCompile(`<(a|form)\s[^>]*>`)

// planHrefRe matches a mods plan page's address, or the post that opens
// one for the mods the portal no longer offers, so a test finds every way
// into the plan whatever its markup says.
var planHrefRe = regexp.MustCompile(`^/worlds/[^/?]+/mods/plan(/gone)?(\?|$)`)

// planEntries reads the links and forms of body that open the mods plan:
// a link's href, a form's action.
func planEntries(body string) (links, forms []map[string]string) {
	for _, m := range entryTagRe.FindAllStringSubmatch(body, -1) {
		attrs := map[string]string{}
		for _, a := range attrRe.FindAllStringSubmatch(m[0][len(m[1])+1:], -1) {
			attrs[a[1]] = html.UnescapeString(a[2])
		}
		switch {
		case m[1] == "a" && planHrefRe.MatchString(attrs["href"]):
			links = append(links, attrs)
		case m[1] == "form" && planHrefRe.MatchString(attrs["action"]):
			forms = append(forms, attrs)
		}
	}
	return links, forms
}

// wantPlanEntriesSwap checks that every way into the plan in body goes with
// htmx, and returns the links' addresses. A form that opens the plan posts
// in place, so its answer's HX-Location loads the plan.
func wantPlanEntriesSwap(t *testing.T, name, body string) []string {
	t.Helper()
	links, forms := planEntries(body)
	var hrefs []string
	for _, a := range links {
		want := map[string]string{"hx-get": a["href"], "hx-target": "body", "hx-select": "unset", "hx-swap": planSwap, "hx-push-url": "true", "data-plan-link": ""}
		for k, v := range want {
			if a[k] != v {
				t.Errorf("%s: the link to %s has %s=%q, want %q", name, a["href"], k, a[k], v)
			}
		}
		hrefs = append(hrefs, a["href"])
	}
	for _, f := range forms {
		_, marked := f["data-in-place"]
		if f["hx-post"] != f["action"] || !marked {
			t.Errorf("%s: the form for %s is not posted in place: %v", name, f["action"], f)
		}
		for k, v := range inPlaceAttrs {
			if f[k] != v {
				t.Errorf("%s: the form for %s has %s=%q, want %q", name, f["action"], k, f[k], v)
			}
		}
	}
	if len(links)+len(forms) == 0 {
		t.Errorf("%s: no way into the plan", name)
	}
	return hrefs
}

// htmxGet is the request htmx makes for a link of the page at from over
// plain HTTP: no Sec-Fetch-Site, HX-Request, and no HX-Target, as its
// target, <body>, has no id.
func (g *modsRig) htmxGet(path, from string) *httptest.ResponseRecorder {
	g.t.Helper()
	return g.harness.get(path, withCookie(g.cookie), withHeader("HX-Request", "true"),
		withHeader("HX-Current-URL", "http://example.com"+from))
}

// wantPlanEntriesReach checks the ways into the plan in body, as
// wantPlanEntriesSwap does, and that htmx's request for each link gets the
// plan, not the button.
func (g *modsRig) wantPlanEntriesReach(t *testing.T, name, body, from string) {
	t.Helper()
	for _, href := range wantPlanEntriesSwap(t, name, body) {
		res := g.htmxGet(href, from)
		page := res.Body.String()
		if res.Code != http.StatusOK || strings.Contains(page, `id="plan-ask"`) || !strings.Contains(page, `id="mod-plan"`) {
			t.Errorf("%s: htmx's request for %s: %d, want the plan\n%s", name, href, res.Code, page)
		}
	}
}

// The Mods tab's ways into the plan: each row's Disable and Remove,
// Match mods to the save, the status's Update all, a row's Update and
// Change version, and the plan panel's Review.
func TestModsTabPlanLinksGoWithHTMX(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	g.portal.AddZip("alpha", "1.1.0")
	g.portal.AddZip("beta", "1.0.0")
	g.portal.AddZip("beta", "1.1.0")
	id := g.world20("Base", "alpha_1.0.0")
	g.pick(id, "beta")
	tab := g.get(modsPath(id))
	wantIn(t, "tab", tab, `id="act-sync"`, `id="act-review-plan"`, "kind=disable", "kind=remove")
	g.wantPlanEntriesReach(t, "mods tab", tab, modsPath(id))

	_, status := g.getStatus(modsPath(id) + "/status")
	wantIn(t, "status", status, `id="act-update-all"`, "Update to 1.1.0")
	g.wantPlanEntriesReach(t, "status", status, modsPath(id))

	search := g.get(worldURL(PathModSearch, id))
	wantIn(t, "search", search, `id="act-review-plan"`)
	g.wantPlanEntriesReach(t, "search", search, worldURL(PathModSearch, id))
}

// Step 2 of Generate: the footer's Review opens the plan with htmx; its
// Next to step 3 is no plan, so it stays a plain link.
func TestStepTwoReviewGoesWithHTMX(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	g.world20("Active")
	id := g.unfinished20("Fresh")
	if links, forms := planEntries(g.get(modsPath(id))); len(links)+len(forms) != 0 {
		t.Errorf("step 2 with no plan links to it: %v %v", links, forms)
	}
	g.pick(id, "alpha")
	body := g.get(modsPath(id))
	wantIn(t, "step 2", body, `id="flow-next" data-review`)
	g.wantPlanEntriesReach(t, "step 2", body, modsPath(id))
}

// SPEC 9.3: the notice's button for mods gone from the portal posts in
// place, and its answer sends htmx to the plan with HX-Location, so the
// plan loads with HX-Request; without script the post's 303 stays.
func TestGoneModsPostOpensThePlanWithHTMX(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("beta", "2.0.0")
	g.portal.AddZip("gamma", "2.0.0")
	id := g.world20("Base", "beta_1.0.0", "gamma_1.0.0")
	_, frag := g.getStatus(modsPath(id) + "/notice")
	wantPlanEntriesSwap(t, "notice", frag)

	gone := worldURL(PathModPlanGone, id)
	origin := withHeader("Origin", "http://example.com")
	plain := g.harness.post(gone, url.Values{}, withCookie(g.cookie), origin)
	to := plain.Header().Get("Location")
	if plain.Code != http.StatusSeeOther || !planHrefRe.MatchString(to) {
		t.Fatalf("without script: %d to %q, want a 303 to the plan", plain.Code, to)
	}
	rec := g.harness.post(gone, url.Values{}, withCookie(g.cookie), origin, withHeader("HX-Request", "true"))
	var loc map[string]string
	if err := json.Unmarshal([]byte(rec.Header().Get("HX-Location")), &loc); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("with htmx: %d, HX-Location %q", rec.Code, rec.Header().Get("HX-Location"))
	}
	want := map[string]string{"target": "body", "select": "", "swap": planSwap}
	for k, v := range want {
		if loc[k] != v {
			t.Errorf("HX-Location %s=%q, want %q", k, loc[k], v)
		}
	}
	if !planHrefRe.MatchString(loc["path"]) || rec.Header().Get("Location") != "" {
		t.Fatalf("HX-Location path %q, Location %q", loc["path"], rec.Header().Get("Location"))
	}
	page := g.htmxGet(loc["path"], modsPath(id)).Body.String()
	if strings.Contains(page, `id="plan-ask"`) || !strings.Contains(page, "beta") || !strings.Contains(page, "gamma") {
		t.Errorf("htmx's request for the plan does not get it\n%s", page)
	}
}

// The Server page's and the switch's fixes, a failure's next step and the
// world page's Match mods after an import are offers: one that opens the
// plan goes with htmx, any other stays plain.
func TestPlanOffersGoWithHTMX(t *testing.T) {
	r := newTestRenderer(t)
	w := world.Summary{ID: "w1", Name: "Base", GameVersion: v20}
	sync := syncOffer(world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemModMissing}}}, "w1")
	gone := &Offer{Path: goneUpdatePath("w1"), Label: i18n.M("mods.plan.button.update", "count", 2), Post: true, Plan: true}
	cases := []struct {
		name string
		page Page
	}{
		{"failure fix", WorldPage{World: w, UpdateFailure: &Failure{Message: i18n.M("mods.sync.offer"), Fix: sync}}},
		{"failure post", WorldPage{World: w, UpdateFailure: &Failure{Message: i18n.M("mods.sync.offer"), Fix: gone}}},
		{"failure next", WorldPage{World: w, UpdateFailure: &Failure{Message: i18n.M("mods.sync.offer"), Next: sync}}},
		{"import sync", WorldPage{World: w, ImportSync: syncPath("w1")}},
	}
	for _, c := range cases {
		_, body := renderIn(t, r, pageCase{c.name, "todd", 200, c.page}, "en")
		wantPlanEntriesSwap(t, c.name, body)
	}
	other := &Offer{Path: modsPath("w1"), Label: i18n.M("mods.changed.next")}
	_, body := renderIn(t, r, pageCase{"other", "todd", 200, WorldPage{World: w, UpdateFailure: &Failure{Message: i18n.M("mods.sync.offer"), Fix: other}}}, "en")
	if strings.Contains(body, `id="act-fix" hx-get`) {
		t.Error("a fix that is not the plan goes with htmx")
	}
}

// WCAG 2.4.3: the plan swapped in from another page's link starts focus at
// its heading, as a page load would, unless a message takes it; its own
// upload, which lands on it again, and a redraw keep their focus.
func TestPlanArrivalFocusesTheHeading(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base")
	path := kindPlanPath(id, mods.KindInstall, "alpha")
	const head = `<h1 tabindex="-1" autofocus>`
	if page := g.htmxGet(path, modsPath(id)).Body.String(); !strings.Contains(page, head) {
		t.Errorf("arrived from the Mods tab: no focus on the heading\n%s", page)
	}
	if page := g.htmxGet(path, path).Body.String(); strings.Contains(page, head) {
		t.Error("a request from the plan page itself moves focus to the heading")
	}
	retry := g.harness.get(path, withCookie(g.cookie), withHeader("HX-Request", "true"),
		withHeader("HX-Current-URL", "http://example.com"+path), withHeader("HX-Trigger", planRetryID))
	if !strings.Contains(retry.Body.String(), head) {
		t.Error("Try again does not move focus to the heading")
	}
	if full := g.get(path); strings.Contains(full, head) {
		t.Error("a page load marks the heading autofocus")
	}
	// A message that takes focus wins over the heading.
	if (ModPlanPage{Arrived: true, Error: i18n.M("mods.error.portal")}).HeadFocus() {
		t.Error("the heading takes focus from the error")
	}
}

// htmx swaps only a 2xx answer, so a plan htmx draws from another page
// answers 200 with a conflict or a portal failure, and the whole page says
// what is wrong; a page load keeps the status that names it (SPEC 9.2,
// 14.10).
func TestPlanDrawnByHTMXAnswers200WithAConflictOrAPortalFailure(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("fp-clash", "1.0.0", "! fp-other")
	g.portal.AddZip("alpha", "1.0.0")
	id := g.world20("Base", "fp-other_1.0.0")
	clash := kindPlanPath(id, mods.KindInstall, "fp-clash")
	if code, _ := g.getStatus(clash); code != http.StatusConflict {
		t.Fatalf("a page load of a plan with a conflict: %d, want 409", code)
	}
	res := g.htmxGet(clash, modsPath(id))
	if body := res.Body.String(); res.Code != http.StatusOK || !strings.Contains(body, `id="plan-conflicts"`) || !strings.Contains(body, "<body>") {
		t.Errorf("htmx's request for a plan with a conflict: %d, want 200 and the whole page with the conflict\n%s", res.Code, body)
	}

	g.portal.FailAPI(http.StatusInternalServerError)
	failing := kindPlanPath(id, mods.KindInstall, "alpha")
	if code, _ := g.getStatus(failing); code != http.StatusBadGateway {
		t.Fatalf("a page load of a plan the portal fails: %d, want 502", code)
	}
	res = g.htmxGet(failing, modsPath(id))
	if body := res.Body.String(); res.Code != http.StatusOK || !strings.Contains(body, `id="plan-error"`) || !strings.Contains(body, `id="plan-retry"`) {
		t.Errorf("htmx's request for a plan the portal fails: %d, want 200 and the page with its error\n%s", res.Code, body)
	}
}

// SPEC 14: a link into the plan writes its address into hx-get through
// html/template, in the tag's own context, so an address with markup in it
// stays one attribute's value.
func TestPlanLinkAttrsEscapeTheAddress(t *testing.T) {
	r := newTestRenderer(t)
	w := world.Summary{ID: "w1", Name: "Base", GameVersion: v20}
	evil := `/worlds/w1/mods/plan?x="><script>alert(1)</script>&y='`
	_, body := renderIn(t, r, pageCase{"evil", "todd", 200, WorldPage{World: w, ImportSync: evil}}, "en")
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("the address broke out of its attribute")
	}
	links, _ := planEntries(body)
	if len(links) != 1 || links[0]["hx-get"] != evil || links[0]["data-plan-link"] != "" {
		t.Errorf("links %v, want one with hx-get %q", links, evil)
	}
}
