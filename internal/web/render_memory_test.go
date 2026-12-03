package web

import (
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/toddawhittaker/foreman/internal/i18n"
)

// liveHeap is the heap in use after a full collection, in bytes.
func liveHeap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The parsed templates are most of what Foreman holds while idle, so they
// must stay small for it to idle under 70 MiB (SPEC 16.2, STACK 11). Each
// page holds only the partials it calls, and English, the language of the
// parse at start, is not parsed or copied again: about 21 MB, against
// about 38 MB if English were copied. Parsing every page with every
// partial held about 65 MB at start and about 120 MB once each page had
// been shown in English.
func TestTemplatesStaySmall(t *testing.T) {
	const limit = 30 << 20
	before := liveHeap()
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	for name := range r.base {
		if _, err := r.page(i18n.English, name); err != nil {
			t.Fatal(err)
		}
	}
	after := liveHeap()
	runtime.KeepAlive(r)
	if after > before && after-before > limit {
		t.Errorf("the templates hold %d MB with every page shown in English, want under %d MB", (after-before)>>20, limit>>20)
	}
}

// A page that calls a template no file defines stops Foreman at start,
// not on the request that reaches the call, even inside a branch that
// rarely runs.
func TestUndefinedTemplateStopsStart(t *testing.T) {
	fsys := fstest.MapFS{
		"templates/layout.html": {Data: []byte(`{{define "layout"}}{{template "content" .}}{{end}}`)},
		"templates/broken.html": {Data: []byte(`{{define "content"}}{{if .}}{{template "no-such-part" .}}{{end}}{{end}}`)},
	}
	_, err := parseTemplates(fsys, nil, (&Renderer{}).sharedFuncs())
	if err == nil || !strings.Contains(err.Error(), "no-such-part") {
		t.Fatalf("got %v, want an error naming no-such-part", err)
	}
}

// A page holds the partials it calls, and those they call in turn, and no
// others.
func TestPageHoldsOnlyThePartialsItCalls(t *testing.T) {
	fsys := fstest.MapFS{
		"templates/layout.html": {Data: []byte(`{{define "layout"}}{{template "head"}}{{template "content" .}}{{end}}`)},
		"templates/head.html":   {Data: []byte(`{{define "head"}}h{{end}}`)},
		"templates/outer.html":  {Data: []byte(`{{define "outer"}}{{template "inner"}}{{end}}`)},
		"templates/inner.html":  {Data: []byte(`{{define "inner"}}i{{end}}`)},
		"templates/unused.html": {Data: []byte(`{{define "unused"}}u{{end}}`)},
		"templates/page.html":   {Data: []byte(`{{define "content"}}{{template "outer"}}{{end}}`)},
	}
	pages, err := parseTemplates(fsys, []string{"head", "outer", "inner", "unused"}, (&Renderer{}).sharedFuncs())
	if err != nil {
		t.Fatal(err)
	}
	p, ok := pages["page"]
	if !ok {
		t.Fatalf("no page parsed: %v", pages)
	}
	for _, want := range []string{"head", "outer", "inner"} {
		if p.tmpl.Lookup(want) == nil {
			t.Errorf("page lacks %s", want)
		}
	}
	if p.tmpl.Lookup("unused") != nil {
		t.Error("page holds a partial it never calls")
	}
}

// Go code renders these templates on their own, for live updates and
// htmx swaps, so each must be in its page's set. The start-up check covers
// only calls between templates, and a page holds only the partials it
// calls, so a name defined in a partial the page stops calling would
// otherwise fail only on the request that renders it.
func TestEveryFragmentIsInItsPage(t *testing.T) {
	r := newTestRenderer(t)
	fragments := map[string][]string{
		"factorymap":      {factoryStateRegion},
		"modsearch":       {"plan-update"},
		"world":           {"save-players-body"},
		"server":          {"mods-notice", "server-toast"},
		"newmap":          {"generate-territories", "generate-preview-invalid", "generate-preview", "generate-chart", "generate-resources", "starmap-svg"},
		"mods":            {"mod-status"},
		"console":         {"console-response"},
		"modsettings":     {"modsettings-form"},
		"flowmodsettings": {"modsettings-form"},
		"versions":        {"version-list", "release-notice"},
		"chat":            {"chat-response", "chat-rows"},
		"publicmods":      {"public-layout"},
	}
	for _, region := range liveRegions {
		fragments["server"] = append(fragments["server"], "server-"+region)
	}
	for page, names := range fragments {
		for _, l := range []i18n.Locale{i18n.English, i18n.Locale("de")} {
			tpl, err := r.page(l, page)
			if err != nil {
				t.Errorf("%s/%s: %v", l, page, err)
				continue
			}
			for _, n := range names {
				if tpl.Lookup(n) == nil {
					t.Errorf("%s/%s has no template %s", l, page, n)
				}
			}
		}
	}
}
