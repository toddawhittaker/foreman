package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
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
	"unicode"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modsettings"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/world"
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

// faviconFile is the static file answered at PathFavicon.
const faviconFile = "icons/favicon.ico"

//go:embed templates/*.html
var templateFS embed.FS

// Everything the pages load ships inside the binary (SPEC 3.7).
//
//go:embed static
var staticFS embed.FS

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

// SignInMethods is which sign-in methods a page offers (SPEC 12.7). The
// zero value is the local-only page.
type SignInMethods struct {
	// OIDC offers single sign-on.
	OIDC bool
	// NoLocal is set when oidc is on and local is not, so password sign-in
	// is not offered.
	NoLocal bool
}

// OIDCPath is where the single sign-on button goes.
func (SignInMethods) OIDCPath() string { return PathOIDCStart }

// SignedOutPage confirms that sign-out ended the session (SPEC 12.8). It
// offers the sign-in methods that are on, as the sign-in page does.
type SignedOutPage struct {
	SignInMethods
}

// SignInPage is the local-account sign-in form (SPEC 12.3, 12.4).
type SignInPage struct {
	// Username refills the field after a failed attempt. The password is
	// never sent back.
	Username      string
	UsernameError i18n.Msg
	PasswordError i18n.Msg
	// Next is the page to return to after signing in; empty means home
	// (SPEC 14.17). It has already passed returnPath.
	Next string
	// RateLimited replaces the field errors with a message to wait
	// (SPEC 12.4). RetryAfter is how long; zero means unknown.
	RateLimited bool
	RetryAfter  time.Duration
	// Busy replaces the field errors with a message to try again shortly:
	// too many password checks were already running.
	Busy bool
	// The page then has no password form when NoLocal is set.
	SignInMethods
}

// SetupPage creates the first admin account on first run (SPEC 12.3).
type SetupPage struct {
	Username      string
	UsernameError i18n.Msg
	PasswordError i18n.Msg
	ConfirmError  i18n.Msg
	// MinPasswordLength, when above zero, is shown as a hint on the
	// password field.
	MinPasswordLength int
}

// ErrorPage is a whole-page error for 403, 404, 500 and any other status.
// Detail, when set, replaces the default explanation for the status; it
// must never contain a secret or an internal error string.
type ErrorPage struct {
	Status int
	Detail i18n.Msg
	// Title, when set, replaces the status's heading.
	Title i18n.Msg
	// ActionPath, when set, adds a primary button with ActionLabel before
	// the link home: the likely next step.
	ActionLabel i18n.Msg
	ActionPath  string
	// Area is the top bar's link for the area the address falls under, and
	// AreaTabs that area's tabs ("settings" or "worlds"), with SettingsTab
	// the settings tab marked current. Render fills them from the address,
	// so an error keeps its area (DESIGN 6, "Sub-navigation").
	Area        string
	AreaTabs    string
	SettingsTab string
}

func (p ErrorPage) navItem() string { return p.Area }

// errorArea is the area an address falls under, for its error page.
func errorArea(path string, p ErrorPage) ErrorPage {
	under := func(prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
	switch {
	case strings.HasPrefix(path, "/settings/"):
		p.Area, p.AreaTabs = generalPath(), "settings"
		// The tabs that have a page under them mark it as current but not the page.
		for prefix, tab := range map[string]string{generalPath(): "general-confirm", PathNotifications: "notification", usersPath(): "user", PathAPITokens: "api-token"} {
			if under(prefix) {
				p.SettingsTab = tab
			}
		}
	case under("/worlds"), under(PathFavorites), under(PathDeleted), under(PathGenerate), under(PathImport):
		p.Area, p.AreaTabs = PathWorlds, "worlds"
	case under(PathSnapshots):
		p.Area = PathSnapshots
	case under(PathConsole), under(PathChat):
		p.Area = PathServer
	}
	return p
}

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

func (SignedOutPage) templateName() string { return "signedout" }
func (SignInPage) templateName() string    { return "signin" }
func (SetupPage) templateName() string     { return "setup" }
func (ErrorPage) templateName() string     { return "error" }

// signInMethods says which sign-in methods are on.
func (s *server) signInMethods() SignInMethods {
	return SignInMethods{OIDC: s.cfg.AuthOIDC, NoLocal: s.cfg.AuthOIDC && !s.cfg.AuthLocal}
}

func (s *server) signInPage(p SignInPage) SignInPage {
	p.SignInMethods = s.signInMethods()
	return p
}

func (s *server) signedOutPage() SignedOutPage {
	return SignedOutPage{s.signInMethods()}
}

func (p SignInPage) hasErrors() bool { return p.RateLimited || p.Busy || len(p.Problems()) > 0 }
func (p SetupPage) hasErrors() bool  { return len(p.Problems()) > 0 }

// Problems lists the field errors in the order the fields appear.
func (p SignInPage) Problems() []Problem {
	if p.RateLimited || p.Busy {
		return nil
	}
	return problems(
		Problem{"username", p.UsernameError},
		Problem{"password", p.PasswordError},
	)
}

// RateLimitMessage says how long to wait before trying to sign in again.
func (p SignInPage) RateLimitMessage() i18n.Msg {
	if p.RetryAfter <= 0 {
		return i18n.M("accounts.signin.ratelimited.unknown")
	}
	m := int((p.RetryAfter + time.Minute - 1) / time.Minute)
	return i18n.M("accounts.signin.ratelimited.minutes", "count", m)
}

// Problems lists the field errors in the order the fields appear.
func (p SetupPage) Problems() []Problem {
	return problems(
		Problem{"username", p.UsernameError},
		Problem{"password", p.PasswordError},
		Problem{"confirm", p.ConfirmError},
	)
}

// PasswordDescribedBy lists the ids of the password field's hint and
// error, whichever are shown.
func (p SetupPage) PasswordDescribedBy() string {
	var ids []string
	if p.MinPasswordLength > 0 {
		ids = append(ids, "password-hint")
	}
	if !p.PasswordError.IsZero() {
		ids = append(ids, "password-error")
	}
	return strings.Join(ids, " ")
}

func problems(all ...Problem) []Problem {
	var out []Problem
	for _, pr := range all {
		if !pr.Message.IsZero() {
			out = append(out, pr)
		}
	}
	return out
}

// Heading is the page's h1 and title for its status.
func (p ErrorPage) Heading() i18n.Msg {
	if !p.Title.IsZero() {
		return p.Title
	}
	switch p.Status {
	case http.StatusForbidden:
		return i18n.M("common.error.forbidden.heading")
	case http.StatusNotFound:
		return i18n.M("common.error.notfound.heading")
	case http.StatusInternalServerError:
		return i18n.M("common.error.internal.heading")
	default:
		return i18n.M("common.error.other.heading")
	}
}

// Explanation says what happened and what to do next (DESIGN 9).
func (p ErrorPage) Explanation() i18n.Msg {
	if !p.Detail.IsZero() {
		return p.Detail
	}
	switch p.Status {
	case http.StatusForbidden:
		return i18n.M("common.error.forbidden.text")
	case http.StatusNotFound:
		return i18n.M("common.error.notfound.text")
	case http.StatusInternalServerError:
		return i18n.M("common.error.internal.text")
	default:
		return i18n.M("common.error.other.text")
	}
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

type staticFile struct {
	body        []byte
	contentType string
	hash        string
}

// Only these types are served, so SHA256SUMS and anything else stays private.
var staticTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
}

// flags are the languages' flag pictures under static/flags, by language
// (DESIGN 6, "User menu"). They stand beside the language's own name, so
// they are decorative.
var flags = map[string]string{
	"en":      "flags/gb.svg",
	"de":      "flags/de.svg",
	"ru":      "flags/ru.svg",
	"zh-Hans": "flags/cn.svg",
	"fr":      "flags/fr.svg",
	"es":      "flags/es.svg",
	"pl":      "flags/pl.svg",
	"cs":      "flags/cz.svg",
}

// flagURL is the static URL of a language's flag, by its tag.
func (r *Renderer) flagURL(tag string) (string, error) {
	f, ok := flags[tag]
	if !ok {
		return "", fmt.Errorf("no flag for language %q", tag)
	}
	return r.staticURL(f)
}

// figure sets a formatted value such as "40.0%" or "1.5 MB" as a figure and
// its unit, so the unit can be drawn quieter. The split is at the last
// space, else where the trailing non-digits begin; a value with neither is
// all figure.
func figure(v string) template.HTML {
	num, unit, sep := v, "", ""
	if i := strings.LastIndexAny(v, " \u00a0\u202f"); i > 0 {
		_, size := utf8.DecodeRuneInString(v[i:])
		num, sep, unit = v[:i], v[i:i+size], v[i+size:]
	} else if i := strings.LastIndexFunc(v, unicode.IsDigit); i >= 0 && i < len(v)-1 {
		num, unit = v[:i+1], v[i+1:]
	}
	out := `<span class="fig">` + template.HTMLEscapeString(num) + `</span>`
	if unit != "" {
		out += template.HTMLEscapeString(sep) + `<span class="unit">` + template.HTMLEscapeString(unit) + `</span>`
	}
	return template.HTML(out) //nolint:gosec // every part of v is escaped above
}

// share is part as a whole percent of part and rest together, for a bar's
// width. A part that is not zero is at least 1, so it still shows.
func share(part, rest uint64) int {
	if part == 0 {
		return 0
	}
	// Floats, so two sizes near the top of uint64 cannot overflow.
	return max(1, int(float64(part)/(float64(part)+float64(rest))*100))
}

// crumbStep is one step of a breadcrumb (DESIGN 6). A step with no Href is
// plain text; the last such step is the page shown, marked Current.
type crumbStep struct {
	Href, Label string
	Current     bool
	// ID names the step for a live update to replace; most have none.
	ID string
}

// tipIcon is an (i) toggletip button: the id of the text it opens, and the
// name of what that text explains, for the tip-icon partial.
type tipIcon struct {
	Controls string
	About    string
}

// tip makes a tipIcon: {{template "tip-icon" (tip "favorite-hint" (t "favorites.make.heading"))}}.
func tip(controls, about string) tipIcon { return tipIcon{controls, about} }

// crumbs makes a breadcrumb's steps from href and label pairs, for the crumb
// partial: {{template "crumb" (crumbs worldsPath (t "common.nav.worlds") "" .Name)}}.
// liveCrumbID is the id of the world's name in the crumb of the pages the
// Server page's live stream serves, which a rename replaces (SPEC 16.3).
const liveCrumbID = "crumb-current"

// liveCrumbs is crumbs whose page shown is the active world, which the live
// stream renames in place (SPEC 16.3).
func liveCrumbs(pairs ...string) ([]crumbStep, error) {
	steps, err := crumbs(pairs...)
	if err == nil && len(steps) > 0 {
		steps[len(steps)-1].ID = liveCrumbID
	}
	return steps, err
}

func crumbs(pairs ...string) ([]crumbStep, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("crumbs: %d arguments, want href and label pairs", len(pairs))
	}
	steps := make([]crumbStep, 0, len(pairs)/2)
	for i := 1; i < len(pairs); i += 2 {
		steps = append(steps, crumbStep{Href: pairs[i-1], Label: pairs[i]})
	}
	// The trail ends on the page shown, never on a link (SPEC 17.18).
	if last := len(steps) - 1; last >= 0 {
		if steps[last].Href != "" {
			return nil, fmt.Errorf("crumbs: the last step links to %s, want the page shown", steps[last].Href)
		}
		steps[last].Current = true
	}
	return steps, nil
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

// sharedFuncs are the template functions that do not depend on the language.
func (r *Renderer) sharedFuncs() template.FuncMap {
	return template.FuncMap{
		"static":               r.staticURL,
		"publicStatic":         r.publicStaticURL,
		"publicFlag":           r.publicFlagURL,
		"publicLangPath":       func() string { return PathPublicLanguage },
		"publicModsSetPath":    func() string { return PathPublicModsSettings },
		"serverPath":           func() string { return PathServer },
		"consolePath":          func() string { return PathConsole },
		"worldsPath":           func() string { return PathWorlds },
		"snapshotsTabPath":     func() string { return PathSnapshots },
		"accountPath":          func() string { return PathAccount },
		"apiTokensPath":        func() string { return PathAPITokens },
		"generalPath":          generalPath,
		"usersPath":            usersPath,
		"auditLogPath":         auditLogPath,
		"aboutPath":            func() string { return PathAbout },
		"about":                aboutOf,
		"notificationsPath":    func() string { return PathNotifications },
		"schedulePath":         func() string { return PathSchedule },
		"scheduleSkipPath":     func() string { return PathScheduleSkip },
		"scheduleUndoSkipPath": func() string { return PathScheduleUndoSkip },
		"flag":                 r.flagURL,
		"figure":               figure,
		"share":                share,
		"crumbs":               crumbs,
		"liveCrumbs":           liveCrumbs,
		"liveCrumbID":          func() string { return liveCrumbID },
		"tip":                  tip,
		"chatPath":             func() string { return PathChat },
		"utc":                  func(t time.Time) string { return t.UTC().Format(notify.TimeLayout) },
		"isoTime":              func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		// day and clock are a table's timestamp in two parts that each
		// never wrap (DESIGN 8.3).
		"day":   func(t time.Time) string { return t.UTC().Format("2006-01-02") },
		"clock": func(t time.Time) string { return t.UTC().Format("15:04 UTC") },
		// momentUTC and momentUTCSeconds are a <time> element for a sentence
		// that holds a time, for tHTML.
		"momentUTC":        momentUTC,
		"momentUTCSeconds": momentUTCSeconds,
		"momentDay":        momentDay,
		"deletedPath":      func() string { return PathDeleted },
		"favoritesPath":    func() string { return PathFavorites },
		"signInPath":       func() string { return PathSignIn },
		"setupPath":        func() string { return PathSetup },
		"signOutPath":      func() string { return PathSignOut },
		"signedOutPath":    func() string { return PathSignedOut },
		"languagePath":     func() string { return PathLanguage },
		"themePath":        func() string { return PathTheme },
		"languages":        func() []i18n.Language { return i18n.Languages },
		// english is a key's English, for a word shown in English beside
		// the page's language, as the language menu's label is.
		"english": func(key string) string { return i18n.English.T(key) },
		// empty, formFoot and message make the input of the empty,
		// form-foot and message partials, workingWords checks the working
		// partial's words, and messageWord is a message kind's word
		// (components.html).
		"empty":        emptyState,
		"formFoot":     formFoot,
		"message":      message,
		"messageWord":  messageWord,
		"workingWords": workingWords,
	}
}

// richTextIcons is the screen-reader text of rich text's icons in loc.
func richTextIcons(loc i18n.Locale) modsettings.RichTextIcons {
	return modsettings.RichTextIcons{Warning: loc.T("mods.richtext.warning"), Info: loc.T("mods.richtext.info")}
}

// localeFuncs are the template functions that speak loc's language
// (SPEC 22.3, 22.4).
func localeFuncs(loc i18n.Locale) template.FuncMap {
	return template.FuncMap{
		// t translates a key: {{t "common.signout"}}, or with arguments
		// {{t "common.signedin" "user" .User}}.
		"t": loc.T,
		// tHTML is one sentence with markup at its placeholders, from link
		// and code: {{tHTML "key" "link" (link "/href" "linkKey") "file" (code .Path)}}.
		"tHTML":  loc.HTML,
		"link":   loc.Link,
		"code":   i18n.Code,
		"codes":  loc.Codes,
		"nowrap": i18n.NoWrap,
		"strong": i18n.Strong,
		// ident wraps a name a program reads, such as a mod's, so it never
		// hyphenates; idents is a list of them.
		"ident":  i18n.Ident,
		"idents": loc.Idents,
		// extLink links to an https address off this site, in a new tab.
		"extLink": loc.ExternalLink,
		// portalPath is a mod's page on the mod portal.
		"portalPath": portalPath,
		// modName is the mod-name partial's input: {{template "mod-name" (modName .Name .Title true)}}.
		"modName": modName,
		// richText and richLine render a mod's own text with the safe
		// subset of the game's rich text (SPEC 14.6); richLine keeps it to
		// one line, for names and labels.
		"richText": func(s string) template.HTML { return modsettings.RichTextHTML(s, true, richTextIcons(loc)) },
		"richLine": func(s string) template.HTML { return modsettings.RichTextHTML(s, false, richTextIcons(loc)) },
		// game marks Factorio's own words, for tHTML.
		"game": i18n.Game,
		// m makes a Msg to fill a placeholder, such as a snapshot label:
		// {{t "key" "label" (m "worlds.snapshot.label.before_restore")}}.
		"m": i18n.M,
		// msg renders an i18n.Msg from a view model; msgHTML one whose
		// arguments hold fragments.
		"msg":      loc.Format,
		"msgHTML":  loc.FormatHTML,
		"bytes":    loc.Bytes,
		"num":      loc.Num,
		"decimal1": loc.OneDecimal,
		"duration": loc.Duration,
		// snapLabel and snapReason show a snapshot's label and why it was
		// taken (see snapshotlabel.go).
		"snapLabel":  func(s world.Snapshot) string { return snapshotLabel(loc, s) },
		"snapReason": func(s world.Snapshot) string { return snapshotReason(loc, s) },
		"lang":       loc.String,
		"jsStrings": func() map[string]any {
			out := make(map[string]any, len(jsKeys))
			for _, k := range jsKeys {
				out[k] = loc.Entry(k)
			}
			return out
		},
	}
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

// funcs are the template functions for loc's language.
func (r *Renderer) funcs(loc i18n.Locale) template.FuncMap {
	funcs := r.sharedFuncs()
	for k, f := range localeFuncs(loc) {
		funcs[k] = f
	}
	return funcs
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

// loadStatic reads every file under static. The stylesheet's parts under
// static/css are served only joined, as foreman.css.
func (r *Renderer) loadStatic() error {
	add := func(name string, body []byte, ct string) {
		sum := sha256.Sum256(body)
		r.static[name] = staticFile{body: body, contentType: ct, hash: hex.EncodeToString(sum[:])[:16]}
	}
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == "static/css" {
				return fs.SkipDir
			}
			return nil
		}
		ct, ok := staticTypes[path.Ext(p)]
		if !ok {
			return nil
		}
		body, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		add(strings.TrimPrefix(p, "static/"), body, ct)
		return nil
	})
	if err != nil {
		return err
	}
	css, err := stylesheet()
	if err != nil {
		return err
	}
	add(stylesheetName, css, staticTypes[".css"])
	return nil
}

// staticURL adds the file's content hash, so a new binary with a changed
// file gets a new URL while unchanged files stay cached.
func (r *Renderer) staticURL(name string) (string, error) {
	f, ok := r.static[name]
	if !ok {
		return "", fmt.Errorf("no static file %q", name)
	}
	return PathStatic + name + "?v=" + f.hash, nil
}

// publicStaticURL is staticURL under PathPublicStatic, for the public page
// (SPEC 9.16).
func (r *Renderer) publicStaticURL(name string) (string, error) {
	u, err := r.staticURL(name)
	return PathPublicStatic + strings.TrimPrefix(u, PathStatic), err
}

// publicFlagURL is flagURL under PathPublicStatic.
func (r *Renderer) publicFlagURL(tag string) (string, error) {
	f, ok := flags[tag]
	if !ok {
		return "", fmt.Errorf("no flag for language %q", tag)
	}
	return r.publicStaticURL(f)
}

// PublicStatic serves the files of Static under PathPublicStatic.
func (r *Renderer) PublicStatic() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, strings.TrimPrefix(req.URL.Path, PathPublicStatic), true)
	}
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

// Static serves the embedded CSS, JavaScript and icons under PathStatic. A
// request carrying the current content hash is cached for a year; any other
// is revalidated.
func (r *Renderer) Static() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, strings.TrimPrefix(req.URL.Path, PathStatic), false)
	})
}

// Favicon answers the request browsers make at the site root, whatever the
// page's own icon links say.
func (r *Renderer) Favicon() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, faviconFile, false)
	})
}

// serveStatic answers with one embedded file. public is for the public
// page's copy: it is always revalidated, and an SVG's policy keeps the frame
// refusal of every public answer (SPEC 14.18).
func (r *Renderer) serveStatic(w http.ResponseWriter, req *http.Request, name string, public bool) {
	f, ok := r.static[name]
	if !ok {
		http.NotFound(w, req)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	if f.contentType == staticTypes[".svg"] {
		// A picture opened on its own runs nothing (the flags hold no script).
		csp := "default-src 'none'; style-src 'unsafe-inline'; sandbox"
		if public {
			csp += "; frame-ancestors 'none'"
		}
		h.Set("Content-Security-Policy", csp)
	}
	h.Set("ETag", `"`+f.hash+`"`)
	if req.URL.Query().Get("v") == f.hash && !public {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, req, name, time.Time{}, bytes.NewReader(f.body))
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
