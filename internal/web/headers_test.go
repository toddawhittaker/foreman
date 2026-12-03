package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/auth"
)

// wantFrameRefusal fails unless h refuses every frame (SPEC 14.13).
func wantFrameRefusal(t *testing.T, what string, h http.Header) {
	t.Helper()
	if !slices.Contains(strings.Split(h.Get("Content-Security-Policy"), "; "), "frame-ancestors 'none'") || h.Get("X-Frame-Options") != "DENY" {
		t.Errorf("%s: framing is not refused: CSP %q, X-Frame-Options %q", what, h.Get("Content-Security-Policy"), h.Get("X-Frame-Options"))
	}
}

// SPEC 14.13: a fragment a signed-in user can load on its own carries the
// full page's framing refusal and nosniff, as does the full page.
func TestFragmentsAndPagesCarryTheHeaders(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	for _, path := range []string{PathVersions, generalPath()} {
		rec := hn.get(path, withCookie(c), withHeader("HX-Request", "true"))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", path, rec.Code)
		}
		wantFrameRefusal(t, "GET "+path, rec.Header())
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s: X-Content-Type-Options %q", path, got)
		}
	}
	// With wiki icons on, a fragment's policy allows them as the page's does.
	if rec := hn.post(generalPath(), generalForm(map[string]string{"wiki_icons": "on"}), withCookie(c)); rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d", rec.Code)
	}
	if got := hn.get(PathVersions, withCookie(c)).Header().Get("Content-Security-Policy"); got != pageCSP(true) {
		t.Errorf("fragment policy with wiki icons on: %q, want %q", got, pageCSP(true))
	}
}

// SPEC 14.13, 23.5: a successful REST answer says nosniff, as refusals do.
func TestAPISuccessCarriesNosniff(t *testing.T) {
	hn := newHarness(t, nil)
	apiOnFor(t, hn)
	u, _, _ := hn.store.UserByUsername(context.Background(), "alice")
	secret, _ := apiToken(t, hn, u, "Script", auth.ScopeRead)
	for _, c := range []struct{ method, path string }{{http.MethodGet, PathAPITools}, {http.MethodPost, toolPath("list_worlds")}} {
		rec := apiReq(hn, c.method, c.path, "", bearer(secret))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d", c.method, c.path, rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s %s: X-Content-Type-Options %q", c.method, c.path, got)
		}
	}
}

// SPEC 14.18: every answer under the public prefix while the page is on
// carries the public headers, the refusals too: a method no route takes, an
// unknown public path, and HEAD. Its no-cache is not replaced by the
// signed-in pages' no-store. Both wiki icon settings answer alike.
func TestPublicRefusalsCarryThePublicHeaders(t *testing.T) {
	for _, wiki := range []bool{false, true} {
		p := newPublicRig(t, "alpha_1.0.0")
		if err := p.store.SetAppSetting(context.Background(), settingWikiIcons.Name, map[bool]string{false: "off", true: "on"}[wiki], "alice", p.clock.Now()); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			method, path string
			want         int
		}{
			{http.MethodPost, PathPublicMods, http.StatusMethodNotAllowed},
			{http.MethodDelete, PublicModsAllPath(p.id), http.StatusMethodNotAllowed},
			{http.MethodHead, PathPublicMods, http.StatusMethodNotAllowed},
			{http.MethodGet, PathPublic + "no-such-thing", http.StatusNotFound},
		} {
			rep := p.do(c.method, c.path, nil, nil)
			what := c.method + " " + c.path
			if rep.StatusCode != c.want {
				t.Errorf("wiki %v, %s: %d, want %d", wiki, what, rep.StatusCode, c.want)
			}
			wantFrameRefusal(t, what, rep.Header)
			if rep.Header.Get("X-Content-Type-Options") != "nosniff" || rep.Header.Get("Referrer-Policy") != "no-referrer" {
				t.Errorf("wiki %v, %s: missing nosniff or referrer policy: %v", wiki, what, rep.Header)
			}
			if cc := rep.Header.Get("Cache-Control"); cc != "no-cache" {
				t.Errorf("wiki %v, %s: Cache-Control %q, want no-cache", wiki, what, cc)
			}
			if strings.Contains(rep.Header.Get("Content-Security-Policy"), "wiki") {
				t.Errorf("wiki %v, %s: a public answer allows the wiki: %q", wiki, what, rep.Header.Get("Content-Security-Policy"))
			}
		}
	}
}

// SPEC 9.16: while the page is off, a public path answers exactly as an
// unknown one, headers included.
func TestPublicOffAnswersAsUnknown(t *testing.T) {
	p := newPublicRig(t)
	p.setting(false)
	unknown := p.do(http.MethodPost, "/no-such-place", nil, nil)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rep := p.do(method, PathPublicMods, nil, nil)
		if rep.StatusCode != http.StatusNotFound {
			t.Errorf("%s while off: %d", method, rep.StatusCode)
		}
		for _, k := range []string{"Cache-Control", "Referrer-Policy", "X-Content-Type-Options", "Content-Security-Policy", "X-Frame-Options", "Allow"} {
			if rep.Header.Get(k) != unknown.Header.Get(k) {
				t.Errorf("%s while off: %s %q, an unknown path has %q", method, k, rep.Header.Get(k), unknown.Header.Get(k))
			}
		}
	}
}

// SPEC 14.10, 14.18: only a page that says it is a public answer keeps the
// public no-cache and goes without wiki images; Render does not guess from
// the address.
func TestRenderKeepsPublicHeadersOnlyForAPublicAnswer(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		page  Page
		cache string
		wiki  bool
	}{
		{ErrorPage{Status: http.StatusNotFound}, "no-store", true},
		{PublicErrorPage{ErrorPage{Status: http.StatusNotFound}}, "no-cache", false},
	} {
		req := httptest.NewRequest(http.MethodGet, PathPublic+"no-such-thing", nil)
		req = req.WithContext(context.WithValue(req.Context(), wikiIconsKey{}, true))
		rec := httptest.NewRecorder()
		setPublicHeaders(rec.Header())
		if err := r.Render(rec, req, http.StatusNotFound, "", LiveState{}, nil, "", c.page); err != nil {
			t.Fatal(err)
		}
		if got := rec.Header().Get("Cache-Control"); got != c.cache {
			t.Errorf("%T: Cache-Control %q, want %q", c.page, got, c.cache)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != pageCSP(c.wiki) {
			t.Errorf("%T: Content-Security-Policy %q, want %q", c.page, got, pageCSP(c.wiki))
		}
	}
}
