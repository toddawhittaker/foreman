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
// must stay small for it to idle under 50 MB (SPEC 16.2, STACK 11). Each
// page holds only the partials it calls, and English, the language of the
// parse at start, is not copied again. Parsing every page with every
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
