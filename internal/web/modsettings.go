package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/modsettings"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The mod settings editor (SPEC 9.6): the page, the form that loads after
// it, and the post that saves the changed values.
const (
	PathModSettingsEdit = "/worlds/{id}/mods/settings"
	PathModSettingsForm = "/worlds/{id}/mods/settings/form"
)

func modSettingsEditPath(id string) string { return worldURL(PathModSettingsEdit, id) }

// modSettingDefs reads a world's setting definitions; tests replace it.
var modSettingDefs = (*game.Controller).ModSettingDefs

func (s *server) modSettingsRoutes() {
	s.mux.HandleFunc("GET "+PathModSettingsEdit, s.requireUser(s.thisSiteOnly(s.handleModSettingsPage)))
	// A definitions cache miss runs the game, which can outlast the usual
	// write deadline, and a large mod pack's form outgrows the usual body
	// limit. Only a post reads the form, since a GET never starts a run
	// (SPEC 14.7): the page's script posts for the form part, a browser
	// without script for the whole page with the form in it.
	s.mux.HandleFunc("GET "+PathModSettingsForm, s.requireUser(s.handleModSettingsFormNav))
	s.handleLong("POST "+PathModSettingsForm, s.requireUser(s.handleModSettingsRead))
	s.handleUpload("POST "+PathModSettingsEdit, fixedLimit(MaxSettingsUpload), s.requireUser(s.handleModSettingsSave))
}

// thisSiteOnly refuses a GET that sameOriginOrUnmarked refuses. Reading the
// mod settings form can start a game run that holds the shared run slot for
// minutes, so a navigation from elsewhere may start none (SPEC 14.3, 14.7).
func (s *server) thisSiteOnly(h func(http.ResponseWriter, *http.Request, store.User)) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if sameOriginOrUnmarked(r) {
			h(w, r, u)
			return
		}
		s.anotherSite(w, r, u)
	}
}

// anotherSite refuses a request that may be another site's. The refusal
// says why and links to the same address, which the admin's click opens
// from this site (SPEC 14.3, 14.7).
func (s *server) anotherSite(w http.ResponseWriter, r *http.Request, u store.User) {
	p := ErrorPage{Status: http.StatusForbidden, Detail: i18n.M("mods.settings.edit.another_site")}
	if to := r.URL.RequestURI(); len(to) <= maxAddress {
		p.ActionLabel, p.ActionPath = i18n.M("mods.settings.edit.retry"), to
	}
	s.page(w, r, http.StatusForbidden, u.Username, p)
}

// mayStartRun reports whether a GET may start costly work as it loads, such
// as a settings run or a mod plan's portal lookups: it is true when
// Sec-Fetch-Site is same-origin or none (Foreman's own page, or an address
// typed or bookmarked), or when there is no Sec-Fetch-Site and the request
// carries HX-Request. A browser sends Sec-Fetch-Site only to HTTPS and
// localhost, so over plain HTTP only HX-Request, which only Foreman's own
// script sends, tells the request apart: another site's page can neither
// navigate with it nor send it without a CORS preflight that Foreman never
// answers. Otherwise the page waits for a button that posts (SPEC 14.7).
func mayStartRun(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
		return isHTMX(r)
	}
	return false
}

// sameOriginOrUnmarked reports whether a request's Sec-Fetch-Site is
// same-origin, none, or absent. It is an allow-list: cross-site, same-site
// and any value a future browser may add are refused. A request with no
// Sec-Fetch-Site passes, since a browser sends none over plain HTTP, so
// this alone does not show that the request came from Foreman's own page:
// a page that may start costly work also asks mayStartRun.
func sameOriginOrUnmarked(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}

// Field kinds, one control each.
const (
	kindBool   = "bool"
	kindInt    = "int"
	kindDouble = "double"
	kindSelect = "select"
	kindText   = "text"
	kindColor  = "color"
	// kindLocked has one allowed value; kindFixed is a type Foreman does
	// not edit.
	kindLocked = "locked"
	kindFixed  = "fixed"
)

// SettingField is one setting as the form shows it.
type SettingField struct {
	ID string
	// Name is the setting's name; Label and Hint are its shown name and
	// description, with the language each is in when it is not the page's.
	Name                string
	Label, Hint         string
	LabelLang, HintLang string
	// RawName says Label is the setting's own name, which no mod translated.
	RawName bool
	Kind    string
	// Value is the control's value as the form posts it; Alpha a color's.
	Value, Alpha string
	Min, Max     string
	Options      []string
	Error        i18n.Msg
	// Default and DefaultAlpha are the mod's own default, as the control
	// posts it, when the value in effect differs from it (SPEC 17.16);
	// HasDefault says so.
	Default, DefaultAlpha string
	HasDefault            bool

	def modsettings.Definition
}

// AlphaID is the id of a color's opacity field.
func (f SettingField) AlphaID() string { return f.ID + "-alpha" }

// Editable says the field is a control rather than a value to read.
func (f SettingField) Editable() bool { return f.Kind != kindLocked && f.Kind != kindFixed }

// Required says the control must hold a value: a number, or text whose
// setting does not allow blank (SPEC 17.13).
func (f SettingField) Required() bool {
	return f.Kind == kindInt || f.Kind == kindDouble || (f.Kind == kindText && !f.def.AllowBlank)
}

// InputMode is the keyboard a number field asks for: a number pad only
// when the value cannot be negative, since phone number pads have no minus.
func (f SettingField) InputMode() string {
	if f.def.Min == nil || minBelowZero(*f.def.Min) {
		return ""
	}
	if f.Kind == kindInt {
		return "numeric"
	}
	return "decimal"
}

func minBelowZero(v modsettings.Value) bool {
	return (v.Type == modsettings.TypeInt && v.Int < 0) || (v.Type == modsettings.TypeDouble && v.Double < 0)
}

// SettingGroup is one mod's settings. Title and Link are for the mod-name
// partial: the mod's title, and whether it links to the mod portal.
type SettingGroup struct {
	Mod    string
	Title  string
	Link   bool
	Fields []SettingField
	// ID is the group's anchor on the page, which an origin line links to.
	ID string
	// Origin says why the mod is installed when other mods name it, such as
	// "Required by X"; zero for a mod nobody names (SPEC 9.6).
	Origin i18n.Msg
}

// ModSettingsPage edits a world's mod settings (SPEC 9.6).
type ModSettingsPage struct {
	World world.Summary
	// Loaded says the form part is filled in; until then the page shows a
	// progress line and fetches it.
	Loaded  bool
	Startup []SettingGroup
	Map     []SettingGroup
	// NewMap says the world has no save yet, so its map settings seed the
	// new map and are edited here (SPEC 9.6).
	NewMap  bool
	PerUser bool
	// HasFile says the world has a mod-settings.dat to download.
	HasFile bool
	// Fingerprint and Seen are the mods folder and the file the form was
	// drawn from (SPEC 9.13).
	Fingerprint, Seen string
	Running           bool
	// RunSnapshot is when the snapshot of an open run of mod changes was
	// taken, on a stopped world: saving keeps it and takes no new one
	// (ADR 0014). Zero when saving takes a snapshot.
	RunSnapshot time.Time
	CountdownForm
	// RunError says why the settings could not be read; Changed that the
	// file changed after the page opened; NoChange that the post changed
	// nothing; Busy what else runs on the world.
	RunError  i18n.Msg
	Changed   bool
	NoChange  bool
	Busy      i18n.Msg
	ImageLink string
	// Fragment says the form part is answered on its own, so it tells
	// screen readers that it loaded (WCAG 4.1.3).
	Fragment bool
	// AskFirst leaves out the script's load: the form is read only once
	// the admin presses the button that posts for it (SPEC 14.7).
	AskFirst bool
}

// WillSummary is the line that says what saving does, and Will the full
// list folded under it; the change_mod_settings preview gives both, so the
// page and the tool name the same snapshot (SPEC 9.6, 21.8, ADR 0014).
func (p ModSettingsPage) WillSummary() i18n.Msg {
	switch {
	case p.Running:
		return i18n.M("mods.settings.edit.summary_running")
	case !p.RunSnapshot.IsZero():
		return i18n.M("mods.settings.edit.summary_kept", "time", momentUTC(p.RunSnapshot))
	}
	return i18n.M("mods.settings.edit.summary")
}

func (p ModSettingsPage) Will() []i18n.Msg {
	var will []i18n.Msg
	if p.Running {
		will = append(will, i18n.M("mods.plan.warn_stop"))
	}
	if p.RunSnapshot.IsZero() {
		will = append(will, i18n.M("mods.plan.snapshot", "world", p.World.Name, "label", i18n.M("worlds.snapshot.label.before_mods")))
	} else {
		will = append(will, i18n.M("mods.plan.step.snapshot_kept", "time", momentUTC(p.RunSnapshot)))
	}
	will = append(will, i18n.M("mods.settings.edit.write", "file", i18n.Code(p.SettingsFile())))
	if p.Running {
		will = append(will, i18n.M("mods.plan.start"))
	}
	return append(will, i18n.M("mods.plan.undo"))
}

func (ModSettingsPage) templateName() string { return "modsettings" }
func (ModSettingsPage) navItem() string      { return PathWorlds }

// Tabs mark the Mods tab as the section the page belongs to.
func (p ModSettingsPage) Tabs() WorldTabs {
	t := worldTabs(p.World, "mods")
	t.Under = true
	return t
}

func (p ModSettingsPage) Path() string { return modSettingsEditPath(p.World.ID) }

// FormPath is the form part, which can take a game run. A post there
// answers with the whole page, the form read first, for a browser without
// script (SPEC 9.6).
func (p ModSettingsPage) FormPath() string { return worldURL(PathModSettingsForm, p.World.ID) }
func (p ModSettingsPage) ModsPath() string { return modsPath(p.World.ID) }

// InFlow is false: the mod settings page's footer has Cancel, not Back.
func (ModSettingsPage) InFlow() bool { return false }

// UploadPath opens the Mods tab's upload of mod-settings.dat.
func (p ModSettingsPage) UploadPath() string { return modsPath(p.World.ID) + "#mod-settings-replace" }
func (p ModSettingsPage) FilePath() string   { return modsPath(p.World.ID) + "/" + world.ModSettingsFile }
func (ModSettingsPage) SettingsFile() string { return world.ModSettingsFile }

// CanSave says the form has a control to change.
func (p ModSettingsPage) CanSave() bool {
	return hasEditable(p.Startup) || (p.NewMap && hasEditable(p.Map))
}

// HasRequired says a control is required, so the form explains the mark
// (DESIGN 7.2).
func (p ModSettingsPage) HasRequired() bool {
	for _, groups := range [][]SettingGroup{p.Startup, p.Map} {
		for _, g := range groups {
			if slices.ContainsFunc(g.Fields, SettingField.Required) {
				return true
			}
		}
	}
	return false
}

// Empty says the enabled mods have no setting to show.
func (p ModSettingsPage) Empty() bool { return len(p.Startup) == 0 && len(p.Map) == 0 }

func hasEditable(groups []SettingGroup) bool {
	for _, g := range groups {
		if slices.ContainsFunc(g.Fields, SettingField.Editable) {
			return true
		}
	}
	return false
}

func (p ModSettingsPage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists each refused value, then the countdown's.
func (p ModSettingsPage) Problems() []Problem {
	var out []Problem
	for _, groups := range [][]SettingGroup{p.Startup, p.Map} {
		for _, g := range groups {
			for _, f := range g.Fields {
				if !f.Error.IsZero() {
					out = append(out, Problem{f.ID, f.Error})
				}
			}
		}
	}
	return append(out, problems(Problem{"countdown", p.CountdownError})...)
}

// modSettingsWorld finds the world in the path when its mod settings can be
// edited, or answers the request itself.
func (s *server) modSettingsWorld(w http.ResponseWriter, r *http.Request, u store.User) (world.Summary, bool) {
	sum, ok := s.modsWorld(w, r, u)
	if ok && (sum.Newer || sum.Unreadable) {
		s.notFound(w, r, u)
		return world.Summary{}, false
	}
	return sum, ok
}

// handleModSettingsPage answers at once, and the page's script loads the
// form; a browser without script posts for it (SPEC 9.6). A request that
// cannot be told from another site's navigation gets the page with a
// button to read the form instead of the script's load (SPEC 14.7).
func (s *server) handleModSettingsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modSettingsWorld(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, ModSettingsPage{World: sum, AskFirst: !mayStartRun(r)})
}

// handleModSettingsRead reads the form, which can take a game run. The
// page's script gets the form part; a browser without script, or a page
// that asked first, the page with the form in it. It is a post, so the
// cross-origin check keeps another site's page from starting the run. A
// failure of Foreman's own still answers with the form, so the page offers
// the retry, the download and the upload (SPEC 9.6, 14.7).
func (s *server) handleModSettingsRead(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modSettingsWorld(w, r, u)
	if !ok {
		return
	}
	p, _, err := s.modSettingsPage(r.Context(), localeOf(r).String(), sum, false)
	if err != nil {
		if r.Context().Err() == nil {
			s.log.Error("read the mod settings", "world", sum.ID, "error", err)
		}
		p = ModSettingsPage{World: sum, Loaded: true, HasFile: p.HasFile, RunError: i18n.M("mods.settings.edit.run.failed")}
	}
	if isHTMX(r) {
		p.Fragment = true
		s.fragment(w, s.withWorldIcons(r, sum.ID), p, "modsettings-form")
		return
	}
	s.page(w, s.withWorldIcons(r, sum.ID), http.StatusOK, u.Username, p)
}

// handleModSettingsFormNav sends a navigation to where the form is read,
// such as the language menu's way back from the page a post answered, to
// the page. It starts nothing (SPEC 14.7).
func (s *server) handleModSettingsFormNav(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modSettingsWorld(w, r, u)
	if !ok {
		return
	}
	http.Redirect(w, r, modSettingsEditPath(sum.ID), http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
}

// settingsState is what a post needs beyond the page: the world's file
// (or the defaults when it has none) and the defaults file, both decoded.
// defaults is nil when the run's defaults file cannot be read.
type settingsState struct {
	file, defaults *modsettings.File
}

// modSettingsPage reads the definitions and the world's file and fills
// the form, with setting names in lang. A failure the page can word is in
// RunError; err is Foreman's own fault.
// startupOnly leaves out the map and per-user settings before the groups
// get their anchors, so an origin links only to a group on the page, as
// step 3 of the guided Generate needs (SPEC 5.6).
func (s *server) modSettingsPage(ctx context.Context, lang string, sum world.Summary, startupOnly bool) (ModSettingsPage, settingsState, error) {
	p := ModSettingsPage{World: sum, Loaded: true, CountdownForm: s.countdownForm(ctx)}
	p.Running = game.IsRunning(s.game.Status(sum.ID).State)
	if !p.Running {
		if run, ok := s.worlds.ModRunSnapshot(sum.ID); ok {
			p.RunSnapshot = run.TakenAt
		}
	}
	p.HasFile = s.hasModSettings(sum.ID)
	var st settingsState
	var err error
	if p.Fingerprint, err = s.worlds.ModsFingerprint(sum.ID); err != nil {
		return p, st, err
	}
	if p.NewMap, err = s.makesNewMap(sum.ID); err != nil {
		return p, st, err
	}
	defs, err := modSettingDefs(s.game, ctx, sum.ID)
	if err != nil {
		// The error may hold text a mod wrote or a host path, so it goes to
		// the log only.
		var known bool
		p.RunError, known = modSettingsRunError(sum, s.installedMods(sum.ID), err)
		switch {
		case ctx.Err() != nil:
		case known:
			// The game's error line goes to the log even when the page
			// names its cause (SPEC 9.6).
			s.log.Warn("read the mod setting definitions", append([]any{"world", sum.ID, "error", err}, runLogAttrs(err)...)...)
		default:
			s.log.Error("read the mod setting definitions", "world", sum.ID, "error", err)
		}
		if errors.Is(err, game.ErrModSettingsImageMissing) {
			p.ImageLink = worldPath(sum.ID)
			if sum.Active {
				p.ImageLink = PathServer
			}
		}
		return p, st, nil
	}
	current, err := s.readModSettings(sum.ID)
	if err != nil {
		return p, st, err
	}
	p.Seen = world.SettingsHash(current)
	// Only a missing entry reads the defaults; a bad defaults file leaves
	// the definition's own default.
	st.defaults, _ = modsettings.Decode(defs.Defaults)
	if current == nil {
		st.file = st.defaults
	} else if st.file, err = modsettings.Decode(current); err != nil {
		st.file = nil
	}
	if st.file == nil {
		s.log.Warn("decode mod-settings.dat", "world", sum.ID, "from_defaults", current == nil, "error", err)
		p.RunError = i18n.M("mods.settings.edit.unreadable")
		return p, st, nil
	}
	p.Startup, p.Map, p.PerUser = settingGroups(defs, st.file, st.defaults, lang)
	if startupOnly {
		p.Map, p.PerUser = nil, false
	}
	s.annotateGroups(sum.ID, &p.Startup, &p.Map)
	return p, st, nil
}

// annotateGroups gives each group its mod's title from the mod's info.json
// and says whether it links to the portal: a folder mod, a built-in one and
// a mod the portal is known to lack are not linked (SPEC 9.15). It also
// says why a mod nobody chose is installed, puts those mods after the rest
// and gives each group its anchor (SPEC 9.6). A mods folder that cannot be
// read leaves the names as they are.
func (s *server) annotateGroups(id string, lists ...*[]SettingGroup) {
	installed, err := s.worlds.Mods(id)
	if err != nil {
		s.log.Warn("read the mod titles", "world", id, "error", err)
		return
	}
	by := make(map[string]world.InstalledMod, len(installed))
	for _, m := range installed {
		by[m.Name] = m
	}
	origins := mods.Origins(installed)
	for i, list := range lists {
		groups := *list
		for j, g := range groups {
			if m, ok := by[g.Mod]; ok {
				groups[j].Title, groups[j].Link = m.Title, !m.Local && !m.BuiltIn && (s.portal == nil || !s.portal.KnownMissing(m.Name))
			}
		}
		// Chosen mods first, then the ones others name; each keeps its order.
		slices.SortStableFunc(groups, func(a, b SettingGroup) int {
			_, ao := origins[a.Mod]
			_, bo := origins[b.Mod]
			return cmp.Compare(btoi(ao), btoi(bo))
		})
		for j := range groups {
			groups[j].ID = fmt.Sprintf("mod-group-%d-%d", i, j)
		}
	}
	// One map over both lists, so a parent whose group is in the other list
	// (a startup setting against a map setting) is still a link. A mod in
	// both lists links to the first.
	anchors := map[string]string{}
	for _, list := range lists {
		for _, g := range *list {
			if _, ok := anchors[g.Mod]; !ok {
				anchors[g.Mod] = g.ID
			}
		}
	}
	for _, list := range lists {
		groups := *list
		for j, g := range groups {
			if o, ok := origins[g.Mod]; ok {
				groups[j].Origin = originMsg(o, anchors, by)
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// originMsg words an origin: "Required by A and B". A parent with a group
// on the page is a link to it; any other shows by its title.
func originMsg(o mods.Origin, anchors map[string]string, by map[string]world.InstalledMod) i18n.Msg {
	names := make([]i18n.Msg, len(o.By))
	for i, name := range o.By {
		title := cmp.Or(by[name].Title, name)
		frag := i18n.Ident(title)
		if id, ok := anchors[name]; ok {
			frag = i18n.Anchor(id, title)
		}
		names[i] = i18n.M("server.list.names", "names", frag)
	}
	// Each key is written out so the catalogue check sees it used (SPEC 22.5).
	switch o.Kind {
	case mods.RecommendedBy:
		return i18n.M("mods.settings.origin.recommended_by", "mods", andNames(names))
	case mods.OfferedBy:
		return i18n.M("mods.settings.origin.offered_by", "mods", andNames(names))
	default:
		return i18n.M("mods.settings.origin.required_by", "mods", andNames(names))
	}
}

// makesNewMap reports whether the world's next start makes its map: it has
// new_map set and no save (SPEC 5.6, 9.6).
func (s *server) makesNewMap(id string) (bool, error) {
	meta, err := s.worlds.Meta(id)
	if err != nil || meta.NewMap == nil {
		return false, err
	}
	save, err := s.loadingSave(id)
	return save == "", err
}

// readModSettings is the world's mod-settings.dat, or nil when it has none.
func (s *server) readModSettings(id string) ([]byte, error) {
	b, err := s.worlds.ReadFile(id, path.Join(world.ModsDir, world.ModSettingsFile), MaxSettingsUpload)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// modSettingsRunError words why the definitions could not be read; known
// is false for a cause the page has no words of its own for. Each leaves
// the file download and upload, which the page offers. A run the game
// failed says the game's cause, naming those of installed, the world's
// mods, that its output names, with a link to the Mods tab (SPEC 9.6, 8.7).
func modSettingsRunError(sum world.Summary, installed []world.InstalledMod, err error) (msg i18n.Msg, known bool) {
	if msg, ok := runFailureMsg(i18n.M("mods.settings.edit.run.game_failed"), sum.ID, installed, err); ok {
		return msg, true
	}
	switch {
	case errors.Is(err, game.ErrModSettingsImageMissing):
		return i18n.M("mods.settings.edit.run.no_image", "version", sum.GameVersion), true
	case errors.Is(err, game.ErrModSettingsOutOfMemory):
		return i18n.M("mods.settings.edit.run.oom"), true
	case errors.Is(err, game.ErrModSettingsTimeout):
		return i18n.M("mods.settings.edit.run.timeout"), true
	case errors.Is(err, game.ErrPreviewBusy):
		return i18n.M("mods.settings.edit.run.busy"), true
	case errors.Is(err, world.ErrBusy):
		return i18n.M("mods.settings.edit.run.world_busy"), true
	case errors.Is(err, world.ErrModsTooBig):
		return i18n.M("mods.settings.edit.run.too_big"), true
	case errors.Is(err, game.ErrModSettingsBadOutput):
		return i18n.M("mods.settings.edit.run.bad_output"), true
	}
	return i18n.M("mods.settings.edit.run.failed"), false
}

// settingGroups turns the definitions into the form's startup and map
// groups, by mod, then order, then name. Hidden settings are left out;
// per-player ones only say whether there are any.
func settingGroups(defs *game.ModSettingDefs, file, defaults *modsettings.File, lang string) (startup, mapGroups []SettingGroup, perUser bool) {
	list := slices.Clone(defs.Defs)
	slices.SortStableFunc(list, func(a, b modsettings.Definition) int {
		return cmp.Or(cmp.Compare(a.Mod, b.Mod), cmp.Compare(a.Order, b.Order), cmp.Compare(a.Name, b.Name))
	})
	add := func(groups []SettingGroup, f SettingField) []SettingGroup {
		if n := len(groups); n > 0 && groups[n-1].Mod == f.def.Mod {
			groups[n-1].Fields = append(groups[n-1].Fields, f)
			return groups
		}
		return append(groups, SettingGroup{Mod: f.def.Mod, Fields: []SettingField{f}})
	}
	for _, d := range list {
		if d.Hidden {
			continue
		}
		switch d.Setting {
		case modsettings.Startup:
			startup = add(startup, newField(d, file, defaults, defs.Locale, lang))
		case modsettings.RuntimeGlobal:
			mapGroups = add(mapGroups, newField(d, file, defaults, defs.Locale, lang))
		case modsettings.RuntimePerUser:
			perUser = true
		}
	}
	return startup, mapGroups, perUser
}

// settingFieldID is a setting's field id and form name; the name is hashed so any
// setting name makes a valid id.
func settingFieldID(d modsettings.Definition) string {
	sum := sha256.Sum256([]byte(string(d.Setting) + "\x00" + d.Name))
	return "ms-" + hex.EncodeToString(sum[:6])
}

func newField(d modsettings.Definition, file, defaults *modsettings.File, loc modsettings.Locale, lang string) SettingField {
	f := SettingField{ID: settingFieldID(d), Name: d.Name, def: d}
	f.Label, f.LabelLang = localeText(loc, lang, d.Name, func(t modsettings.LocaleText) string { return t.Name })
	if f.Label == "" {
		f.Label, f.RawName = d.Name, true
	}
	f.Hint, f.HintLang = localeText(loc, lang, d.Name, func(t modsettings.LocaleText) string { return t.Description })
	v, ok := currentValue(d, file, defaults)
	// Factorio 1.1 stores an int setting as a double.
	if ok && d.Type == modsettings.TypeInt && v.Type == modsettings.TypeDouble {
		v = modsettings.Value{Type: modsettings.TypeInt, Int: int64(math.Round(v.Double))}
	}
	switch {
	case !d.Editable:
		f.Kind = kindFixed
		return f
	case len(d.AllowedValues) == 1:
		f.Kind = kindLocked
	case len(d.AllowedValues) > 1:
		f.Kind = kindSelect
		for _, a := range d.AllowedValues {
			f.Options = append(f.Options, formatValue(a))
		}
	default:
		f.Kind = map[modsettings.ValueType]string{
			modsettings.TypeBool: kindBool, modsettings.TypeInt: kindInt, modsettings.TypeDouble: kindDouble,
			modsettings.TypeString: kindText, modsettings.TypeColor: kindColor,
		}[d.Type]
		if f.Kind == "" {
			f.Kind = kindFixed
			return f
		}
	}
	if d.Min != nil {
		f.Min = formatValue(*d.Min)
	}
	if d.Max != nil {
		f.Max = formatValue(*d.Max)
	}
	if !ok {
		if f.Kind != kindLocked {
			// Nothing to show or keep: not offered for editing.
			f.Kind = kindFixed
			return f
		}
		v = d.AllowedValues[0]
	}
	if d.Type == modsettings.TypeColor {
		f.Value, f.Alpha = colorHex(v.Color), formatFloat(scaleColor(v.Color).A)
	} else {
		f.Value = formatValue(v)
	}
	if d.Default != nil && f.Kind != kindLocked {
		dv := *d.Default
		if d.Type == modsettings.TypeInt && dv.Type == modsettings.TypeDouble {
			dv = modsettings.Value{Type: modsettings.TypeInt, Int: int64(math.Round(dv.Double))}
		}
		f.Default = formatValue(dv)
		if d.Type == modsettings.TypeColor {
			f.DefaultAlpha = formatFloat(scaleColor(dv.Color).A)
		}
		f.HasDefault = f.Default != f.Value || f.DefaultAlpha != f.Alpha
	}
	return f
}

// localeText picks a setting's text in the page's language, else English,
// and says the language when it is not the page's (SPEC 22.3).
func localeText(loc modsettings.Locale, lang, name string, pick func(modsettings.LocaleText) string) (text, textLang string) {
	if t := pick(loc[lang][name]); t != "" {
		return t, ""
	}
	if lang != "en" {
		if t := pick(loc["en"][name]); t != "" {
			return t, "en"
		}
	}
	return "", ""
}

// fitsDefinition reports whether a stored value is of the setting's type. A
// mod that changed the type leaves the old value in the file until the world
// restarts, and the game resets it then. Factorio 1.1 stores an int as a
// double.
func fitsDefinition(d modsettings.Definition, v modsettings.Value) bool {
	return v.Type == d.Type || (d.Type == modsettings.TypeInt && v.Type == modsettings.TypeDouble)
}

// currentValue is the setting's value in the world's file, else in the
// defaults file, else the definition's default. A stored value of another
// type than the definition's counts as missing.
func currentValue(d modsettings.Definition, file, defaults *modsettings.File) (modsettings.Value, bool) {
	for _, f := range []*modsettings.File{file, defaults} {
		if f == nil {
			continue
		}
		if v, ok, err := f.Get(d.Setting, d.Name); err == nil && ok && fitsDefinition(d, v) {
			return v, true
		}
	}
	if d.Default != nil {
		return *d.Default, true
	}
	return modsettings.Value{}, false
}

func formatFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// formatValue writes a value as its control posts it.
func formatValue(v modsettings.Value) string {
	switch v.Type {
	case modsettings.TypeBool:
		return strconv.FormatBool(v.Bool)
	case modsettings.TypeInt:
		return strconv.FormatInt(v.Int, 10)
	case modsettings.TypeDouble:
		return formatFloat(v.Double)
	case modsettings.TypeString:
		return v.String
	case modsettings.TypeColor:
		return colorHex(v.Color)
	}
	return ""
}

// scaleColor reads a color the game wrote in 0 to 255 as 0 to 1, as the
// game does when any component is above 1.
func scaleColor(c modsettings.Color) modsettings.Color {
	if c.R > 1 || c.G > 1 || c.B > 1 || c.A > 1 {
		return modsettings.Color{R: c.R / 255, G: c.G / 255, B: c.B / 255, A: c.A / 255}
	}
	return c
}

// colorHex is a color's #rrggbb, for the color input.
func colorHex(c modsettings.Color) string {
	c = scaleColor(c)
	byteOf := func(f float64) int {
		if math.IsNaN(f) {
			return 0
		}
		return int(math.Round(math.Min(math.Max(f, 0), 1) * 255))
	}
	return fmt.Sprintf("#%02x%02x%02x", byteOf(c.R), byteOf(c.G), byteOf(c.B))
}

// colorRaw turns the color input and its opacity into the four
// components Validate reads; ok is false for a color that is not #rrggbb.
func colorRaw(hexColor, alpha string) (string, bool) {
	b, err := hex.DecodeString(strings.TrimPrefix(hexColor, "#"))
	if err != nil || len(b) != 3 || !strings.HasPrefix(hexColor, "#") {
		return "", false
	}
	parts := []string{}
	for _, c := range b {
		parts = append(parts, formatFloat(float64(c)/255))
	}
	return strings.Join(append(parts, strings.TrimSpace(alpha)), ","), true
}

// settingChange is one value the post changes.
type settingChange struct {
	def   modsettings.Definition
	value modsettings.Value
}

// handleModSettingsSave writes the changed settings as one mod change
// (SPEC 9.6, 9.13): on a running world the countdown, stop, snapshot,
// write, check and start; on a stopped one the snapshot and the write.
func (s *server) handleModSettingsSave(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modSettingsWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	countdown, stop := s.readCountdown(r)
	p, st, err := s.modSettingsPage(r.Context(), localeOf(r).String(), sum, false)
	if err != nil {
		s.fail(w, r, "read the mod settings", err)
		return
	}
	r = s.withWorldIcons(r, sum.ID)
	changes, status := s.checkModSettingsSave(r, &p, countdown)
	if status != 0 {
		s.page(w, r, status, u.Username, p)
		return
	}
	if len(changes) == 0 {
		p.NoChange = true
		s.page(w, r, http.StatusOK, u.Username, p)
		return
	}
	op, err := modSettingsOp(p, st, changes)
	if err != nil {
		s.fail(w, r, "write the changed mod settings", err)
		return
	}
	s.applyMods(w, r, u, sum, op, stop, "", modResult{Retry: p.Path()})
}

// checkModSettingsSave runs the checks both save handlers make before a
// save, in order, and reads the changed values. A status other than 0 says
// to show p again with it: the form's run failed, the form was drawn from
// other files, for a game that has since started or stopped, or with the
// map settings shown otherwise (SPEC 17.8), a value or the countdown is
// refused, or another action runs on the world. A form without the flags
// counts as stopped and saved. No changes and no status means nothing to
// save, which each handler answers its own way.
func (s *server) checkModSettingsSave(r *http.Request, p *ModSettingsPage, countdown CountdownForm) ([]settingChange, int) {
	if !p.RunError.IsZero() {
		return nil, http.StatusBadGateway
	}
	if r.PostFormValue("fingerprint") != p.Fingerprint || r.PostFormValue("seen") != p.Seen ||
		(r.PostFormValue("running") == "1") != p.Running || (r.PostFormValue("map") == "1") != p.NewMap {
		// Nothing is kept from the post: the current form shows.
		p.Changed = true
		return nil, http.StatusConflict
	}
	changes := p.readChanges(func(f *SettingField) (settingChange, bool) { return readField(r, f) })
	p.Countdown = countdown.Countdown
	if p.Running {
		p.CountdownError = countdown.CountdownError
	}
	if p.hasErrors() {
		return nil, http.StatusUnprocessableEntity
	}
	if len(changes) == 0 {
		return nil, 0
	}
	if busy := s.worldBusy(p.World.ID); !busy.IsZero() {
		p.Busy = busy
		return nil, http.StatusConflict
	}
	return changes, 0
}

// readChanges reads each editable field with read, the map settings too
// when they seed a new map, and returns the values that changed.
func (p *ModSettingsPage) readChanges(read func(*SettingField) (settingChange, bool)) []settingChange {
	var changes []settingChange
	each := func(groups []SettingGroup) {
		for gi := range groups {
			for fi := range groups[gi].Fields {
				if c, ok := read(&groups[gi].Fields[fi]); ok {
					changes = append(changes, c)
				}
			}
		}
	}
	each(p.Startup)
	if p.NewMap {
		each(p.Map)
	}
	return changes
}

// modSettingsOp is the mod change that writes the changed settings, bound
// to the files the page was drawn from (SPEC 9.6, 9.13).
func modSettingsOp(p ModSettingsPage, st settingsState, changes []settingChange) (game.ModOp, error) {
	data, err := encodeChanges(st, changes)
	if err != nil {
		return game.ModOp{}, err
	}
	names := make([]string, len(changes))
	for i, c := range changes {
		names[i] = c.def.Name
	}
	summary := clipSummary("edit mod settings: " + strings.Join(names, ", "))
	return game.ModOp{Change: world.ModChange{Settings: data, SettingsSeen: p.Seen}, Fingerprint: p.Fingerprint, Summary: summary}, nil
}

// readField reads one control from the post: a box posts "true" or
// nothing, a colour its hex and alpha.
func readField(r *http.Request, f *SettingField) (settingChange, bool) {
	raw := r.PostFormValue(f.ID)
	switch f.Kind {
	case kindBool:
		raw = strconv.FormatBool(raw == "true")
	case kindColor:
		raw += " " + r.PostFormValue(f.AlphaID())
	}
	return parseField(f, raw)
}

// parseField reads one value as text: "true" or "false" for a box, and for
// a colour its hex with the alpha after a space, the shown alpha when left
// out. A value the same as the form showed is untouched and never checked
// (SPEC 9.6). A refused value stays in the field with its error.
func parseField(f *SettingField, raw string) (settingChange, bool) {
	if !f.Editable() {
		return settingChange{}, false
	}
	switch f.Kind {
	case kindBool:
		if raw == f.Value {
			return settingChange{}, false
		}
		f.Value = raw
	case kindColor:
		hexColor, alpha, hasAlpha := strings.Cut(raw, " ")
		if !hasAlpha {
			alpha = f.Alpha
		}
		hexColor = strings.ToLower(hexColor)
		if hexColor == f.Value && alpha == f.Alpha {
			return settingChange{}, false
		}
		f.Value, f.Alpha = hexColor, alpha
		var ok bool
		if raw, ok = colorRaw(hexColor, decimalPoint(kindDouble, strings.TrimSpace(alpha))); !ok {
			f.Error = fieldError(f, &modsettings.ValidationError{MessageID: "color"})
			return settingChange{}, false
		}
	default:
		// A text input drops line breaks from its value, so a value that
		// holds one posts without it untouched.
		if raw == f.Value || (f.Kind == kindText && raw == stripLineBreaks(f.Value)) {
			return settingChange{}, false
		}
		f.Value = raw
	}
	v, verr := modsettings.Validate(f.def, decimalPoint(f.Kind, raw))
	if verr != nil {
		f.Error = fieldError(f, verr)
		return settingChange{}, false
	}
	return settingChange{def: f.def, value: v}, true
}

// decimalPoint reads a decimal comma, as many languages write one, as the
// point the game's numbers use: "2,5" is 2.5. Whole numbers and text are
// left as typed.
func decimalPoint(kind, raw string) string {
	if kind == kindDouble && strings.Count(raw, ",") == 1 && !strings.Contains(raw, ".") {
		return strings.Replace(raw, ",", ".", 1)
	}
	return raw
}

func stripLineBreaks(s string) string { return strings.NewReplacer("\r", "", "\n", "").Replace(s) }

// fieldError words a refused value with the setting's shown name. The
// message ids are listed one by one so the catalogue check sees each.
func fieldError(f *SettingField, e *modsettings.ValidationError) i18n.Msg {
	var args []any
	for k, v := range e.Params {
		args = append(args, k, v)
	}
	// The name keeps its language and its no-translate mark (SPEC 22.3).
	var name any = f.Label
	switch {
	case f.RawName:
		name = i18n.Ident(f.Label)
	case f.LabelLang != "":
		name = i18n.Game(f.Label)
	}
	args = append(args, "setting", name)
	switch strings.TrimPrefix(e.MessageID, "mods.settings.edit.err.") {
	case "range":
		_, hasMin := e.Params["min"]
		_, hasMax := e.Params["max"]
		switch {
		case hasMin && !hasMax:
			return i18n.M("mods.settings.edit.err.range_min", args...)
		case hasMax && !hasMin:
			return i18n.M("mods.settings.edit.err.range_max", args...)
		case !hasMin && !hasMax:
			// Beyond what the file can hold, with no limit of the mod's own.
			return i18n.M("mods.settings.edit.err.number", args...)
		}
		return i18n.M("mods.settings.edit.err.range", args...)
	case "whole":
		return i18n.M("mods.settings.edit.err.whole", args...)
	case "number":
		return i18n.M("mods.settings.edit.err.number", args...)
	case "allowed":
		return i18n.M("mods.settings.edit.err.allowed", args...)
	case "blank":
		return i18n.M("mods.settings.edit.err.blank", args...)
	case "long":
		return i18n.M("mods.settings.edit.err.long", args...)
	case "text":
		return i18n.M("mods.settings.edit.err.text", args...)
	case "color":
		return i18n.M("mods.settings.edit.err.color", args...)
	case "bool":
		return i18n.M("mods.settings.edit.err.bool", args...)
	case "locked":
		return i18n.M("mods.settings.edit.err.locked", args...)
	case "hidden":
		return i18n.M("mods.settings.edit.err.hidden", args...)
	}
	return i18n.M("mods.settings.edit.err.other", args...)
}

// encodeChanges sets each change in the world's file, or in the defaults
// file when the world has none, and keeps every other byte (SPEC 9.6, 14.6).
func encodeChanges(st settingsState, changes []settingChange) ([]byte, error) {
	for _, c := range changes {
		if err := st.file.Set(c.def.Setting, c.def.Name, c.value, st.defaults); err != nil {
			return nil, fmt.Errorf("set %s: %w", c.def.Name, err)
		}
	}
	return st.file.Encode()
}

// EditSettingsPath is the mod settings editor, linked first in the Mods
// tab's Mod settings panel.
func (p ModsPage) EditSettingsPath() string { return modSettingsEditPath(p.World.ID) }
