package web

import (
	"net/http"
	"strings"

	"github.com/toddawhittaker/foreman/internal/modsettings"
)

// isHTMX reports whether htmx sent r, which then swaps part of the page in
// rather than loading a whole one. htmx sends "true"; any value counts, so a
// request that says it is htmx is never treated as a full page load.
func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") != "" }

// goOn sends the browser to another page of Foreman's own. The browser
// follows a 303 inside an htmx request and hands htmx the page to swap into
// a fragment, so an htmx request gets HX-Redirect, which makes htmx leave
// the page instead; any other request gets the 303.
func goOn(w http.ResponseWriter, r *http.Request, to string) {
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // a local path Foreman built
}

// worldActivityID is the id of the activity block on the World page
// (world.html) and the Mods page (mods.html), which reloads itself while an
// action runs.
const worldActivityID = "world-activity"

// activityPoll reports whether r is that block's reload. Any other htmx
// request to the page, such as a form that swaps <main> in place, wants the
// whole page.
func activityPoll(r *http.Request) bool {
	return isHTMX(r) && r.Header.Get("HX-Trigger") == worldActivityID
}

// modPlanID is the id of the review page's plan (modplan.html), which its
// fix and remove links redraw in place.
const modPlanID = "mod-plan"

// planRedraw reports whether r is one of those redraws. Any other htmx
// request to the page, such as a zip upload that swaps <main> in place and
// lands there, wants the whole page.
func planRedraw(r *http.Request) bool {
	return isHTMX(r) && r.Header.Get("HX-Target") == modPlanID
}

// fragment answers with one named template of a page, for htmx.
func (s *server) fragment(w http.ResponseWriter, r *http.Request, p Page, name string) {
	s.fragmentStatus(w, r, http.StatusOK, p, name)
}

// fragmentStatus is fragment with another status, for a refusal the page
// swaps in all the same.
func (s *server) fragmentStatus(w http.ResponseWriter, r *http.Request, status int, p Page, name string) {
	var b strings.Builder
	if err := s.render.Fragment(&b, localeOf(r), p, name); err != nil {
		s.fail(w, r, "render "+name, err)
		return
	}
	// Object markers become the mod's own icon, or wiki images when the
	// setting is on, as in a whole page.
	body := []byte(b.String())
	if id, idx, ok := modIconsOf(r); ok {
		body = modsettings.ShowModIcons(body, id, idx)
	}
	wiki := wikiIconsOf(s.readWikiIcons(r))
	if wiki {
		body = modsettings.ShowWikiIcons(body)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	// A fragment's address can be loaded on its own, so it refuses frames
	// and limits images as a whole page does (SPEC 14.10, 14.13).
	setFrameRefusal(h)
	h.Set("Content-Security-Policy", pageCSP(wiki))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
