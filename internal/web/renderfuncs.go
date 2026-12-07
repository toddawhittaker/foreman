package web

import (
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modsettings"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/world"
)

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
		"planSwap":             func() string { return planSwap },
		"planRetryID":          func() string { return planRetryID },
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

// funcs are the template functions for loc's language.
func (r *Renderer) funcs(loc i18n.Locale) template.FuncMap {
	funcs := r.sharedFuncs()
	for k, f := range localeFuncs(loc) {
		funcs[k] = f
	}
	return funcs
}
