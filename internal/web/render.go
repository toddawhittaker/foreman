package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template/parse"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modsettings"
	"github.com/toddawhittaker/foreman/internal/notify"
)

// Paths the templates link to or post to. The router serves these.
const (
	PathWorlds    = "/worlds"
	PathSignIn    = "/signin"
	PathSetup     = "/setup"
	PathSignOut   = "/signout"
	PathSignedOut = "/signed-out"
	PathLanguage  = "/language"
	PathTheme     = "/theme"
	PathStatic    = "/static/"
	PathFavicon   = "/favicon.ico"
)

// Foreman's own settings pages (SPEC 12.9, 12.12, 13.1).
func generalPath() string  { return "/settings/general" }
func usersPath() string    { return "/settings/users" }
func auditLogPath() string { return "/settings/audit-log" }

func userDeletePath(id int64) string { return userActionPath(id, "delete") }

// userActionPath is the path of an action on one user, such as "rename".
func userActionPath(id int64, action string) string {
	return usersPath() + "/" + strconv.FormatInt(id, 10) + "/" + action
}

//go:embed templates/*.html
var templateFS embed.FS

// jsKeys lists the catalogue keys the page scripts use; layout.html puts
// their text in the #i18n JSON block. jsstrings.go fills it in an init
// function, so the scripts' keys live in one file of their own.
var jsKeys []string

// Page is the view model of one full page. Only the types in this package
// implement it, so a page can never be rendered with another page's data.
type Page interface {
	templateName() string
}

// Problem is one entry in a form's error summary (DESIGN 7.2): the id of
// the field at fault and the same words as that field's error.
type Problem struct {
	FieldID string
	Message i18n.Msg
}

// maxListRows is how many rows a saves or snapshots table shows before
// "Show older".
const maxListRows = 50

// publicPage is a page anyone may see without signing in (SPEC 9.16). It is
// drawn in the public layout, which loads only from /public/static/ and
// links back into Foreman only through the product name.
type publicPage interface {
	Page
	public()
}

// PublicErrorPage is a refusal under the public prefix while the public
// page is on, such as a 405 or an unknown public path. It is drawn as any
// ErrorPage, in the signed-in layout's shell, but answers as the public
// page around it: its no-cache stays and it never allows wiki images
// (SPEC 14.10, 14.18). handleUnknown and handlePublic send it.
type PublicErrorPage struct{ ErrorPage }

// publicAnswer marks a page whose answer keeps the public headers: a
// public page, or a refusal under the public prefix.
type publicAnswer interface {
	Page
	publicAnswer()
}

func (PublicErrorPage) publicAnswer() {}

func problems(all ...Problem) []Problem {
	var out []Problem
	for _, pr := range all {
		if !pr.Message.IsZero() {
			out = append(out, pr)
		}
	}
	return out
}

// view is what every template receives: the signed-in user for the layout
// and the page's own view model.
type view struct {
	User string
	Page Page
	// Return is the page the language menu comes back to, else empty, which
	// means home (see menuReturn).
	Return string
	// Theme is the theme the menu chose: auto, light or dark (themeOf).
	Theme string
	// Lamp is the server's state for the lamp beside Server in the main
	// navigation, on every page (DESIGN 7.5).
	Lamp LiveState
	// Banner is the API token expiry banner's lines (SPEC 12.10).
	Banner []TokenRow
	// Renewed names the token a banner Renew just renewed, for the Done
	// message at the top of whichever page it came back to.
	Renewed string
	// Newer is the version of a newer Foreman release for About, else empty
	// (SPEC 17).
	Newer string
}

// Current is true when the nav link to path names this page, so it gets
// aria-current (DESIGN 6).
func (v view) Current(path string) bool {
	n, ok := v.Page.(interface{ navItem() string })
	return ok && n.navItem() == path
}

// LiveURL is where the page's live updates stream from, or "" for a page
// that has none (SPEC 16.3).
func (v view) LiveURL() string {
	l, ok := v.Page.(interface{ liveURL() string })
	if !ok {
		return ""
	}
	return l.liveURL()
}

// StripURL is where a signed-in page without a stream of its own gets the
// status strip's live state, or "" when it has a stream or shows no state
// (SPEC 16.3, DESIGN 6 Shell).
func (v view) StripURL() string {
	if v.User == "" || !v.Lamp.Have || v.LiveURL() != "" {
		return ""
	}
	return PathStripEvents
}

// Failed is true when a form page is showing errors, so the title can say
// so first (WCAG 3.3.1 and 2.4.2).
func (v view) Failed() bool {
	f, ok := v.Page.(interface{ hasErrors() bool })
	return ok && f.hasErrors()
}

// Renderer holds the parsed templates, once per language, and the
// embedded static files.
type Renderer struct {
	// base holds each page parsed with English functions, and the files
	// each was parsed from.
	base   map[string]parsedPage
	static map[string]staticFile

	// mu guards pages, each other language's parse of a page, made on
	// first use: parsing every page for every language at start would take
	// about a second and hold a copy of every page per language.
	mu    sync.Mutex
	pages map[pageKey]*template.Template
}

type pageKey struct {
	loc  i18n.Locale
	name string
}

// partials are template files that no route renders on their own. Each
// defines templates that pages include; a page is parsed with only the
// partials it calls (parseTemplates).
var partials = []string{"mapgenform", "generatepreview", "failure", "modportal", "dropzone", "mapexchange", "saveplayers", "worldexportcard", "genflowsteps", "modsettingsform", "components", "pagehead", "toast", "oncesecret"}

func isPartial(name string) bool { return slices.Contains(partials, name) }

const layoutFile = "templates/layout.html"

func templateFile(name string) string { return "templates/" + name + ".html" }

// sharedRenderer is the one Renderer of the process. A Renderer's parsed
// templates and static files never change after NewRenderer returns, so
// every handler can share it; building one per handler costs hundreds of
// megabytes of parse trees, which made the tests, which build many
// handlers, run out of memory.
var sharedRenderer = sync.OnceValues(NewRenderer)

// parsedPage is one page parsed in English, and the files it was parsed
// from, so another language can parse the same files.
type parsedPage struct {
	tmpl  *template.Template
	files []string
}

// NewRenderer parses every page once and hashes every static file once.
// Parsing at start means a broken template stops Foreman before it serves
// anything; each other language's parse is made when first rendered.
func NewRenderer() (*Renderer, error) {
	r := &Renderer{static: map[string]staticFile{}, pages: map[pageKey]*template.Template{}}
	if err := r.loadStatic(); err != nil {
		return nil, err
	}
	base, err := parseTemplates(templateFS, partials, r.funcs(i18n.English))
	if err != nil {
		return nil, err
	}
	r.base = base
	return r, nil
}

// parseTemplates parses each page under templates in fsys with the layout
// and only the partials it calls, directly or through another partial.
// Parsing every page with every partial held about 65 MB of parse trees
// at start, most of Foreman's idle memory (SPEC 16.2). The files are
// parsed in the order layout, page, partials, so a partial's empty
// default never replaces a page's own definition. A call to a template no
// file defines is an error here, wherever the call sits, rather than on
// the request that reaches it.
func parseTemplates(fsys fs.FS, partials []string, funcs template.FuncMap) (map[string]parsedPage, error) {
	definedIn := map[string]string{}
	callsIn := map[string][]string{}
	for _, p := range partials {
		f := templateFile(p)
		t, err := template.New(p).Funcs(funcs).ParseFS(fsys, f)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", p, err)
		}
		for _, d := range t.Templates() {
			definedIn[d.Name()] = f
			callsIn[f] = append(callsIn[f], calledTemplates(d)...)
		}
	}
	files, err := fs.Glob(fsys, "templates/*.html")
	if err != nil {
		return nil, err
	}
	pages := map[string]parsedPage{}
	for _, f := range files {
		name := strings.TrimSuffix(path.Base(f), ".html")
		if f == layoutFile || slices.Contains(partials, name) {
			continue
		}
		// The layout and page alone, parsed only to find what they call.
		own, err := template.New(name).Funcs(funcs).ParseFS(fsys, layoutFile, f)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		var queue []string
		for _, d := range own.Templates() {
			queue = append(queue, calledTemplates(d)...)
		}
		need := []string{layoutFile, f}
		for len(queue) > 0 {
			call := queue[0]
			queue = queue[1:]
			pf, ok := definedIn[call]
			if !ok {
				if own.Lookup(call) == nil {
					return nil, fmt.Errorf("template %s, or a partial it loads, calls template %q, which no template file defines", name, call)
				}
				continue
			}
			if !slices.Contains(need, pf) {
				need = append(need, pf)
				queue = append(queue, callsIn[pf]...)
			}
		}
		t, err := template.New(name).Funcs(funcs).ParseFS(fsys, need...)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		pages[name] = parsedPage{tmpl: t, files: need}
	}
	return pages, nil
}

// calledTemplates names every template that t calls, in any branch.
func calledTemplates(t *template.Template) []string {
	if t.Tree == nil {
		return nil
	}
	var out []string
	var walk func(n parse.Node)
	walk = func(n parse.Node) {
		switch n := n.(type) {
		case *parse.ListNode:
			if n != nil {
				for _, c := range n.Nodes {
					walk(c)
				}
			}
		case *parse.TemplateNode:
			out = append(out, n.Name)
		case *parse.IfNode:
			walk(n.List)
			walk(n.ElseList)
		case *parse.RangeNode:
			walk(n.List)
			walk(n.ElseList)
		case *parse.WithNode:
			walk(n.List)
			walk(n.ElseList)
		}
	}
	walk(t.Tree.Root)
	return out
}

func (r *Renderer) template(loc i18n.Locale, p Page) (*template.Template, error) {
	if _, ok := r.base[p.templateName()]; !ok {
		return nil, fmt.Errorf("no template for %T", p)
	}
	return r.page(loc, p.templateName())
}

// page is the named page's template in loc's language, or in English for a
// language Foreman does not have. English is the parse made at start. The
// first call for another language parses the page's files again with that
// language's functions, which holds less than copying the English parse
// would (html/template copies every parse tree); later calls, and calls
// racing the first, get the same parse.
func (r *Renderer) page(loc i18n.Locale, name string) (*template.Template, error) {
	if !slices.ContainsFunc(i18n.Languages, func(l i18n.Language) bool { return l.Tag == loc }) {
		loc = i18n.English
	}
	base, ok := r.base[name]
	if !ok {
		return nil, fmt.Errorf("no template %q", name)
	}
	if loc == i18n.English {
		return base.tmpl, nil
	}
	key := pageKey{loc, name}
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.pages[key]; ok {
		return t, nil
	}
	t, err := template.New(name).Funcs(r.funcs(loc)).ParseFS(templateFS, base.files...)
	if err != nil {
		return nil, fmt.Errorf("parse template %s in %s: %w", name, loc, err)
	}
	r.pages[key] = t
	return t, nil
}

// menuReturn is the address the user menu's forms go back to. A GET page is
// its own address. Any other request came from a form, whose address answers
// only POST, so it is the page the form was on, from a same-site Referer.
// Without a usable one it is empty, which means home (SPEC 22.2, 14.17).
func menuReturn(req *http.Request) string {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return menuReturnPath(req.URL.RequestURI())
	}
	ref, err := url.Parse(req.Referer())
	if err != nil || ref.Host == "" || ref.Host != req.Host {
		return ""
	}
	return menuReturnPath(ref.RequestURI())
}

// shell is what a page's frame shows around the page itself.
type shell struct {
	// User is the signed-in username, or empty to hide the sign-out form.
	User string
	// Lamp is the server's state for the main navigation, unset to show none.
	Lamp LiveState
	// Banner is the signed-in user's API tokens near or past expiry (SPEC
	// 12.10).
	Banner []TokenRow
	// Newer is a newer Foreman release for About, else empty.
	Newer string
}

// Render writes page p as a complete HTML document with the given status,
// in the language of req (localeOf), inside the frame sh. The page is
// rendered in full before anything is written, so on error the response is
// untouched and the caller can still send an ErrorPage.
func (r *Renderer) Render(w http.ResponseWriter, req *http.Request, status int, sh shell, p Page) error {
	if e, ok := p.(ErrorPage); ok && e.Area == "" {
		p = errorArea(req.URL.Path, e)
	}
	t, err := r.template(localeOf(req), p)
	if err != nil {
		return err
	}
	v := view{User: sh.User, Page: p, Return: menuReturn(req), Theme: themeOf(req), Lamp: sh.Lamp, Banner: sh.Banner, Renewed: renewedName(req, sh.User), Newer: sh.Newer}
	// The menu's forms go back here, never with a toast's result (DESIGN 6, "Toasts").
	v.Return = withoutToastResults(v.Return, v.Toasts())
	layout := "layout"
	_, public := p.(publicPage)
	if public {
		layout = "public-layout"
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, layout, v); err != nil {
		return fmt.Errorf("render %s: %w", p.templateName(), err)
	}
	page := buf.Bytes()
	h := w.Header()
	// A refusal under the public prefix while the page is on comes as a
	// PublicErrorPage, with the public headers already set. It keeps them,
	// so it answers like the public page around it (SPEC 14.18).
	_, refusal := p.(publicAnswer)
	publicAnswer := public || refusal
	// A public answer never uses wiki icons (SPEC 14.10).
	wiki := wikiIconsOf(req) && !publicAnswer
	// A mod's own icon comes first; the wiki's picks up the rest (SPEC 14.10).
	if id, idx, ok := modIconsOf(req); ok && !public {
		page = modsettings.ShowModIcons(page, id, idx)
	}
	if wiki {
		page = modsettings.ShowWikiIcons(page)
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	// Pages can show who is signed in; the back button after sign-out must
	// not. A public answer shows nobody and keeps the public no-cache.
	if !publicAnswer {
		h.Set("Cache-Control", "no-store")
	}
	// Pages carry sign-in forms, so no other site may frame them. Images
	// load from Foreman and data: URLs only, and from the wiki while the
	// admin's setting is on (SPEC 14.10); a public page never uses it.
	setFrameRefusal(h)
	h.Set("Content-Security-Policy", pageCSP(wiki))
	// The star map's wiki pictures are SVG images, which cannot carry a
	// referrer policy of their own, so while the wiki setting is on the whole
	// page sends none (SPEC 14.10).
	if wiki {
		h.Set("Referrer-Policy", "no-referrer")
	}
	// The language follows a cookie and the request's Accept-Language.
	h.Set("Vary", "Cookie, Accept-Language")
	w.WriteHeader(status)
	_, err = w.Write(page)
	return err
}

// renewedName is the token named by a done=renewed return, for a
// signed-in GET.
func renewedName(req *http.Request, user string) string {
	if user == "" || req.Method != http.MethodGet {
		return ""
	}
	q := req.URL.Query()
	if q.Get("done") != tokenDoneRenewed {
		return ""
	}
	return q.Get("name")
}

// Fragment writes one named template of page p on its own, in loc's
// language, for a live update of part of the page.
func (r *Renderer) Fragment(w io.Writer, loc i18n.Locale, p Page, name string) error {
	t, err := r.template(loc, p)
	if err != nil {
		return err
	}
	return t.ExecuteTemplate(w, name, p)
}

// momentUTC is a <time> element for t in UTC, for a sentence that holds a
// time (SPEC 17.11).
func momentUTC(t time.Time) i18n.Fragment {
	return i18n.Moment(t.UTC().Format(time.RFC3339), t.UTC().Format(notify.TimeLayout))
}

// momentDay is a <time> element for a sentence that holds a date alone.
func momentDay(t time.Time) i18n.Fragment {
	return i18n.Day(t.UTC().Format(time.RFC3339), t.UTC().Format("2006-01-02"))
}

// momentUTCSeconds is momentUTC to the second, for a time that tells one
// snapshot from the next.
func momentUTCSeconds(t time.Time) i18n.Fragment {
	return i18n.Moment(t.UTC().Format(time.RFC3339), t.UTC().Format("2006-01-02 15:04:05 UTC"))
}
