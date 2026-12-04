package web

import (
	"context"
	"net/http"

	"github.com/toddawhittaker/foreman/internal/modsettings"
)

// Game icons from the Factorio wiki are opt-in (SPEC 13.1, 14.10). The
// setting is read once per page and carried in the request's context, so
// the page's headers and its object tags agree.

type wikiIconsKey struct{}

// withWikiIcons records in r whether the wiki icons setting is on.
func withWikiIcons(r *http.Request, on bool) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), wikiIconsKey{}, on))
}

// wikiIconsOf reports whether r's page shows wiki icons; off when unset.
func wikiIconsOf(r *http.Request) bool {
	on, _ := r.Context().Value(wikiIconsKey{}).(bool)
	return on
}

// pageCSP is a signed-in page's Content-Security-Policy: no other site may
// frame it, it runs script only from Foreman's own files, never inline, and
// it loads images from itself and data: URLs, plus the wiki while its icons
// are on. base-uri 'none' keeps an injected <base> element from pointing the
// page's own script addresses at another site.
func pageCSP(wiki bool) string {
	csp := "frame-ancestors 'none'; script-src 'self'; base-uri 'none'; img-src 'self' data:"
	if wiki {
		csp += " " + modsettings.WikiHost
	}
	return csp
}

// readWikiIcons returns r carrying the setting, reading the store only when
// r does not carry it yet, so a page or fragment answer reads it once and
// every use of it agrees.
func (s *server) readWikiIcons(r *http.Request) *http.Request {
	if _, ok := r.Context().Value(wikiIconsKey{}).(bool); ok {
		return r
	}
	return withWikiIcons(r, s.wikiIconsOn(r.Context()))
}

// wikiIconsOn reads the setting for a request. A store that cannot be read
// counts as off, so a fault never lets a page contact the wiki.
func (s *server) wikiIconsOn(ctx context.Context) bool {
	if s.store == nil {
		return false
	}
	on, ok := readBoolSetting(ctx, s.store, settingWikiIcons)
	return on && ok
}
