package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// setupDoneQuery marks the world's page reached by step 4's Finish, whose
// Ready note is then its Done box (SPEC 5.6).
const setupDoneQuery = "setup"

// newMapSkippedQuery marks step 4 reached by step 3 passing itself on, for
// the note that says why (SPEC 5.6).
const newMapSkippedQuery = "skipped"

// NewMapPage is step 4 of the guided Generate: the map settings and preview
// of a world whose map is not made yet, laid out from the planets its mods
// add (SPEC 5.6).
type NewMapPage struct {
	World world.Summary
	// Why says this world's map settings cannot be set here, and the page
	// shows only that.
	Why i18n.Msg
	// Loading is the page without its form, which the script loads after it.
	Loading bool
	// AskFirst leaves out the script's load: the form is read only once
	// the button asks, since the request may be another site's (SPEC 14.7).
	AskFirst bool
	Form     NewMapForm
	// CanPreview is true when this Foreman can make map previews.
	CanPreview bool
	Preview    *PreviewView
	// Builtin says why the built-in planets are used instead of the world's
	// own list; zero when the list is the world's (SPEC 5.6, 14.6).
	Builtin i18n.Msg
	// BuiltinFixes remove the mods the game's error names, when Builtin
	// names any (SPEC 5.6, 8.7).
	BuiltinFixes []Offer
	// BuiltinFailed says the world's planets could not be read at all, or
	// a mod is named like Foreman's helper, so the warning offers its Mods
	// tab.
	BuiltinFailed bool
	// Gone lists the controls the saved settings name that the world's mods
	// no longer add; the next save leaves them out (SPEC 5.6).
	Gone []string
	// SaveError says why the save was refused.
	SaveError i18n.Msg
	// SaveLinks are the links that do what SaveError says to (SPEC 17.9).
	SaveLinks []NewMapLink
	// Unsaved says the form holds settings the world does not have yet,
	// though the page loaded with them, as after a fill (SPEC 5.6).
	Unsaved bool
	// NoModSettings says step 3 has nothing to set (SPEC 5.6).
	NoModSettings bool
	// Skipped says step 3 passed itself on to this page, for its note.
	Skipped bool
	// NoMods says the world has no mods of its own, so step 2 was passed
	// over and the step bar does not tick it (SPEC 5.6).
	NoMods bool
	// NoAccount says, for a world with no mods, that no factorio.com
	// account is set, so the page says mod downloads need one first.
	NoAccount bool
}

// NewMapLink is a link a message offers, to do what it says (SPEC 17.9).
type NewMapLink struct {
	ID, Path string
	Label    i18n.Msg
}

// msgExchangeOtherLine refuses a map exchange string of another game line,
// telling the person to change the world's version (SPEC 5.6).
const msgExchangeOtherLine = "newmap.error.exchange_other_line"

// ExchangeOtherLine is true when the exchange string was of another game
// line, so the error offers the world's page, where its version changes.
func (p NewMapPage) ExchangeOtherLine() bool { return p.Form.ExchangeError.Key == msgExchangeOtherLine }

// builtinFailure words why the world's planets could not be read: a mod
// named like Foreman's helper, a refused or missing list, or a failed run,
// kept or not. A run the game failed names the world's own mod or mods its
// output names, by title, with the plans that remove the world's own;
// otherwise the game's cause follows the sentence (SPEC 5.6, 8.7). failed
// says the list could not be read at all, or a mod is named like Foreman's
// helper, so the warning offers the Mods tab. installed is the world's mods.
func builtinFailure(installed []world.InstalledMod, id string, err error) (why i18n.Msg, fixes []Offer, failed bool) {
	switch {
	case errors.Is(err, game.ErrControlModTaken):
		// A world mod named like Foreman's helper: it stays so until that mod
		// goes (SPEC 5.6, ADR 0033).
		return i18n.M("mapgen.preview.control_mod_taken"), nil, true
	case errors.Is(err, game.ErrPlanetsRefused):
		return i18n.M("newmap.builtin.refused"), nil, false
	case errors.Is(err, game.ErrPlanetsMissing):
		return i18n.M("newmap.builtin.missing"), nil, false
	}
	c, ran := readRunCause(installed, err)
	if ran && c.Mod != nil {
		return builtinClash(c), removeOffers(id, c.Mod, c.Other), true
	}
	lead := i18n.M("newmap.builtin.failed")
	if errors.Is(err, game.ErrModSettingsKept) {
		lead = i18n.M("newmap.builtin.failed_kept")
	}
	if ran {
		if cause := c.msg(id); !cause.IsZero() {
			return join(lead, cause), nil, true
		}
	}
	return lead, nil, true
}

// builtinClash words a failed planets read that names c.Mod, one of the
// world's own mods.
func builtinClash(c runCause) i18n.Msg {
	switch {
	case c.Kind == crashreasons.ModConflict && c.Other != nil:
		return i18n.M("newmap.builtin.mod_conflict_with", "mod", modTitle(c.Mod), "other", modTitle(c.Other))
	case c.Kind == crashreasons.ModConflict && c.OtherNamed:
		return i18n.M("newmap.builtin.mod_conflict_other", "mod", modTitle(c.Mod))
	case c.Kind == crashreasons.ModConflict:
		return i18n.M("newmap.builtin.mod_conflict", "mod", modTitle(c.Mod))
	}
	return i18n.M("newmap.builtin.mod_failed", "mod", modTitle(c.Mod))
}

// removeOffers are the plans that remove mod and, when it is the world's
// own, other: a built-in mod is never removed. When the two share a title,
// each is labelled by its name, so the two links never read alike (SPEC
// 17.1).
func removeOffers(id string, mod, other *world.InstalledMod) []Offer {
	label := modTitle
	if other != nil && cmp.Or(mod.Title, mod.Name) == cmp.Or(other.Title, other.Name) {
		label = func(m *world.InstalledMod) i18n.Fragment { return i18n.Ident(m.Name) }
	}
	remove := func(m *world.InstalledMod) Offer {
		return Offer{Path: kindPlanPath(id, mods.KindRemove, m.Name), Label: i18n.M("mods.flag.fix_remove", "mod", label(m)), Plan: true}
	}
	offers := []Offer{remove(mod)}
	if other != nil && !other.BuiltIn {
		offers = append(offers, remove(other))
	}
	return offers
}

// crashedWorldMod is the world's own mod (not a built-in one) a failed
// run's event line or a path into a mod's files names, matched as
// game.WorldCrashMods matches (SPEC 5.6, 8.7); nil when it names none.
func crashedWorldMod(installed []world.InstalledMod, err error) *world.InstalledMod {
	name := game.CrashedMod(err)
	if name == "" {
		return nil
	}
	m, _ := game.WorldCrashMods(game.LoadReason{Mod: name}, installed)
	return m
}

// installedMods is the world's mods, for naming the one a failed planets
// read names; nil when they cannot be read.
func (s *server) installedMods(id string) []world.InstalledMod {
	if s.worlds == nil {
		return nil
	}
	installed, _ := s.worlds.Mods(id)
	return installed
}

// hasOwnMods says the world has a mod that is not built into the game. A
// list that cannot be read says no, so the step bar does not tick step 2
// for work it cannot show was done: it reads "Mods (none)" and stays a link.
func (s *server) hasOwnMods(id string) bool {
	list, err := s.worlds.Mods(id)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(list, func(m world.InstalledMod) bool { return !m.BuiltIn })
}

// ModsPath is the world's Mods tab, step 2.
func (p NewMapPage) ModsPath() string { return modsPath(p.World.ID) }

// newMapSaveIdle checks the world's server is down before a save; tests
// replace it.
var newMapSaveIdle = func(s *server, id string) error { return s.newMapIdle(id) }

// NewMapForm is the map part of step 4, with the world it is for.
type NewMapForm struct {
	MapForm
	ID       string
	Name     string
	Version  string
	SpaceAge bool
}

// RefreshPath is where step 4's settings are redrawn.
func (f NewMapForm) RefreshPath() string { return newMapPath(f.ID) + "/refresh" }

func (NewMapPage) templateName() string { return "newmap" }
func (NewMapPage) navItem() string      { return PathWorlds }

func (p NewMapPage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists the form's errors in the order the fields appear.
func (p NewMapPage) Problems() []Problem {
	return append(p.Form.Problems(), problems(Problem{"newmap-save", p.SaveError})...)
}

// Paths the page uses.
func (p NewMapPage) Path() string { return newMapPath(p.World.ID) }

// ReadPath is where the script and the button post for the page with its
// form, keeping step 3's skip note.
func (p NewMapPage) ReadPath() string {
	if p.Skipped {
		return newMapPath(p.World.ID) + "/form?" + newMapSkippedQuery + "=1"
	}
	return newMapPath(p.World.ID) + "/form"
}

// skippedPath is step 4 after step 3 passed itself on.
func skippedPath(id string) string { return newMapPath(id) + "?" + newMapSkippedQuery + "=1" }

func (p NewMapPage) WorldPath() string { return worldPath(p.World.ID) }
func (NewMapPage) PreviewPath() string { return PathGeneratePreview }
func (p NewMapPage) Steps() []FlowStep {
	steps := flowSteps(p.World.ID, flowStepMap, p.NoModSettings)
	if p.NoMods {
		modsPassedOver(steps)
	}
	return steps
}

// AccountPath is the factorio.com account form, which comes back to step 2.
func (p NewMapPage) AccountPath() string { return accountLink(modsPath(p.World.ID)) }
func (p NewMapPage) Back() FlowLink      { return flowBack(p.Steps()) }
func (p NewMapPage) ShowForm() bool      { return p.Why.IsZero() && !p.Loading }

// The steps of the guided Generate (SPEC 5.6).
const (
	flowStepWorld = iota + 1
	flowStepMods
	flowStepModSettings
	flowStepMap
)

// FlowStep is one step of the guided Generate's step bar, a link to it, or
// plain text when Path is empty because the step cannot be opened yet. A
// skipped step is plain text unless it can still be done, as step 2 passed
// with no mods can.
type FlowStep struct {
	Number  int
	Path    string
	Label   i18n.Msg
	Current bool
	// Skipped is a step with nothing to do, drawn apart from one that
	// cannot be opened yet (SPEC 17.10).
	Skipped bool
	// Done is a step before the current one that was not skipped; the
	// step bar ticks it (SPEC 5.6).
	Done bool
}

// modsPassedOver marks step 2 of a bar that is past it as passed over: the
// world has no mods of its own, so it reads "Mods (none)" and is not ticked
// as done. It stays a link, so mods can still be added (SPEC 5.6).
func modsPassedOver(steps []FlowStep) {
	st := &steps[flowStepMods-1]
	if !st.Done {
		return
	}
	st.Label, st.Skipped, st.Done = i18n.M("newmap.steps.mods_none"), true, false
}

// FlowLink is a link in a step's footer, such as its Back.
type FlowLink struct {
	Path  string
	Label i18n.Msg
}

// flowBackLabel names where a Back to step n goes.
func flowBackLabel(n int) i18n.Msg {
	switch n {
	case flowStepWorld:
		return i18n.M("newmap.back.world")
	case flowStepMods:
		return i18n.M("newmap.back.mods")
	}
	return i18n.M("newmap.back.mod_settings")
}

// flowBack is the footer's Back: the nearest earlier step that is a link,
// so a skipped step 3 sends step 4 back to step 2. None on step 1 (SPEC 5.6).
func flowBack(steps []FlowStep) FlowLink {
	back := FlowLink{}
	for _, st := range steps {
		if st.Current {
			return back
		}
		if st.Path != "" {
			back = FlowLink{Path: st.Path, Label: flowBackLabel(st.Number)}
		}
	}
	return FlowLink{}
}

// flowSteps is the step bar of world id, with current marked. With no world
// yet (step 1), step 1 is Generate's page and the others have no path.
// noModSettings marks step 3 as skipped: no mod has a startup setting.
func flowSteps(id string, current int, noModSettings bool) []FlowStep {
	steps := []FlowStep{
		{Number: flowStepWorld, Path: PathGenerate, Label: i18n.M("newmap.steps.world")},
		{Number: flowStepMods, Label: i18n.M("newmap.steps.mods")},
		{Number: flowStepModSettings, Label: i18n.M("newmap.steps.mod_settings")},
		{Number: flowStepMap, Label: i18n.M("newmap.steps.map")},
	}
	if id != "" {
		steps[0].Path, steps[1].Path, steps[2].Path, steps[3].Path = worldPath(id), modsPath(id), flowModSettingsPath(id), newMapPath(id)
		if noModSettings {
			steps[2].Path, steps[2].Label, steps[2].Skipped = "", i18n.M("newmap.steps.mod_settings_none"), true
		}
	}
	for i := range steps {
		steps[i].Current = steps[i].Number == current
		steps[i].Done = steps[i].Number < current && !steps[i].Skipped
	}
	return steps
}

// newMapRoutes registers step 4. The preview endpoints stay Generate's.
func (s *server) newMapRoutes() {
	s.flowModSettingsRoutes()
	s.mux.HandleFunc("GET "+PathNewMap, s.requireUser(s.handleNewMap))
	// Reading the planet list can start a game run, so only a post reads
	// the form: the page's script and, without script, the button (SPEC 14.7).
	s.mux.HandleFunc("GET "+PathNewMap+"/form", s.requireUser(s.handleNewMapFormNav))
	s.handleLong("POST "+PathNewMap+"/form", s.requireUser(s.handleNewMapRead))
	s.handleUpload("POST "+PathNewMap, fixedLimit(generateFormLimit), s.requireUser(s.handleNewMapSave))
	s.handleUpload("POST "+PathNewMap+"/refresh", fixedLimit(generateFormLimit), s.requireUser(s.handleNewMapRefresh))
}

// newMapWorld reads the world of a step 4 request, and the page that says
// why its map cannot be set, if it cannot: only an Unfinished world, one
// with new_map and no save, has step 4 (SPEC 5.6).
func (s *server) newMapWorld(w http.ResponseWriter, r *http.Request, u store.User) (NewMapPage, bool) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return NewMapPage{}, false
	}
	p := NewMapPage{World: sum, NoModSettings: s.noModSettings(sum.ID), NoMods: !s.hasOwnMods(sum.ID)}
	p.NoAccount = p.NoMods && !s.downloadsOn(r.Context())
	_, lineOK := mapgen.Line(sum.GameVersion)
	switch {
	case sum.Unreadable:
		p.Why = i18n.M("newmap.why.unreadable")
	case sum.Newer:
		p.Why = i18n.M("newmap.why.newer")
	case sum.Archived:
		p.Why = i18n.M("newmap.why.archived")
	case !sum.Unfinished:
		p.Why = i18n.M("newmap.why.made")
	case !lineOK:
		p.Why = i18n.M("newmap.why.version", "version", sum.GameVersion)
	}
	if !p.Why.IsZero() {
		s.page(w, r, http.StatusConflict, u.Username, p)
		return p, false
	}
	return p, true
}

// catalogue is the world's planets and controls, and why the built-in ones
// are used when the world's own list cannot be (SPEC 5.6, 14.6). It never
// fails: the planet list comes only from the world's mods, never from a form.
func (s *server) catalogue(ctx context.Context, r *http.Request, sum world.Summary) (mapgen.Catalogue, i18n.Msg, []Offer, bool) {
	cat, err := worldCatalogue(s, ctx, sum, localeOf(r))
	if err == nil {
		return cat, i18n.Msg{}, nil, false
	}
	// The reason may hold text a mod wrote, so it goes to the log only.
	s.log.Warn("read the world's planets", append([]any{"world", sum.ID, "error", err}, runLogAttrs(err)...)...)
	why, fixes, failed := builtinFailure(s.installedMods(sum.ID), sum.ID, err)
	return cat, why, fixes, failed
}

// newMapInput is what step 4's map form is laid out for.
func newMapInput(sum world.Summary, cat mapgen.Catalogue) mapInput {
	line, _ := mapgen.Line(sum.GameVersion)
	return mapInput{Line: line, Cat: cat, MapKey: mapKey(line, cat.SpaceAge), Version: sum.GameVersion}
}

// handleNewMap shows step 4 without its form. Reading the form waits for
// the world's planet list, which can start a game run, so a GET never
// reads it: the page's script posts for it, and without script a button
// does. A request that cannot be told from another site's navigation gets
// the page with only the button (SPEC 5.6, 14.7, 17.19).
func (s *server) handleNewMap(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	p.Skipped = r.URL.Query().Get(newMapSkippedQuery) != ""
	p.Loading, p.AskFirst = true, !mayStartRun(r)
	p.CanPreview = s.previewer != nil
	s.page(w, r, http.StatusOK, u.Username, p)
}

// handleNewMapRead is step 4 with its form read, for the page's own script
// as the page loads and for the button a browser without script, or a page
// that asked first, posts. It is a post, so the cross-origin check keeps
// another site's page from starting the run (SPEC 5.6, 14.7).
func (s *server) handleNewMapRead(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	p.Skipped = r.URL.Query().Get(newMapSkippedQuery) != ""
	s.newMapWithForm(w, r, u, p)
}

// handleNewMapFormNav sends a navigation to where the button posts, such
// as the language menu's way back from the page the post answered, to
// the page.
func (s *server) handleNewMapFormNav(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	to := newMapPath(p.World.ID)
	if r.URL.Query().Get(newMapSkippedQuery) != "" {
		to = skippedPath(p.World.ID)
	}
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
}

// newMapWithForm answers with step 4 and its form, read from the world's
// planet list, which can take a game run.
func (s *server) newMapWithForm(w http.ResponseWriter, r *http.Request, u store.User, p NewMapPage) {
	cat, why, fixes, failed := s.catalogue(r.Context(), r, p.World)
	p.Builtin, p.BuiltinFixes, p.BuiltinFailed = why, fixes, failed
	in := newMapInput(p.World, cat)
	f := MapForm{cat: cat, Preset: defaultPreset, Line: in.Line,
		Presets: mapgen.Presets(in.Line), MapKey: in.MapKey, Tab: tabResources}
	seed := MapGenText{}
	meta, err := s.worlds.Meta(p.World.ID)
	if err != nil {
		s.fail(w, r, "read the world's new map", err)
		return
	}
	if nm := meta.NewMap; nm != nil {
		if slices.Contains(f.Presets, nm.Preset) {
			f.Preset = nm.Preset
		}
		if nm.Seed != nil {
			seed.Value = strconv.FormatUint(uint64(*nm.Seed), 10)
		}
	}
	f.fill(in.Version, &seed)
	files := world.FavoriteFiles{}
	for _, name := range []string{world.MapGenSettingsFile, world.MapSettingsFile} {
		c, err := s.worlds.ReadConfig(p.World.ID, name)
		if err != nil {
			s.fail(w, r, "read the world's map settings", err)
			return
		}
		if name == world.MapGenSettingsFile {
			files.MapGenSettings = c.Data
		} else {
			files.MapSettings = c.Data
		}
	}
	if len(files.MapGenSettings) > 0 || len(files.MapSettings) > 0 {
		// A control the mods no longer add would ride along in the raw box,
		// so it is taken out before the form is filled (SPEC 5.6).
		p.Gone = mapgen.StaleControls(files.MapGenSettings, cat)
		files.MapGenSettings = withoutControls(files.MapGenSettings, p.Gone)
		// The files are laid over the preset; damaged ones leave the preset.
		if filled := f; filled.fillFromFiles(in.Version, files) {
			f = filled
			if f.MapGen.Seed.Value == "" {
				f.MapGen.Seed.Value = seed.Value
			}
		}
	}
	rules, _ := mapgen.AchievementRules(in.Version)
	f.MapGen.markAchievements(rules)
	f.reasons(in.Version, nil, nil, rules)
	p.Form = newMapForm(p.World, f)
	p.CanPreview = s.previewer != nil
	s.page(w, r, http.StatusOK, u.Username, p)
}

// withoutControls is a map-gen-settings.json without the named autoplace
// controls, its other members in their order; a file it cannot read comes
// back as it is.
func withoutControls(mapGen []byte, names []string) []byte {
	if len(names) == 0 {
		return mapGen
	}
	top, ok := orderedMembers(mapGen)
	if !ok {
		return mapGen
	}
	for i, m := range top {
		if m.key != "autoplace_controls" {
			continue
		}
		controls, ok := orderedMembers(m.val)
		if !ok {
			return mapGen
		}
		controls = slices.DeleteFunc(controls, func(c jsonMember) bool { return slices.Contains(names, c.key) })
		top[i].val = writeMembers(controls)
	}
	return writeMembers(top)
}

// newMapForm wraps a map form with the world it is for.
func newMapForm(sum world.Summary, f MapForm) NewMapForm {
	return NewMapForm{MapForm: f, ID: sum.ID, Name: sum.Name, Version: sum.GameVersion, SpaceAge: f.cat.SpaceAge}
}

// readNewMap reads a posted step 4 form with the world's own catalogue.
func (s *server) readNewMap(r *http.Request, p *NewMapPage, kind readKind) (world.NewMapFiles, bool) {
	cat, why, fixes, failed := s.catalogue(r.Context(), r, p.World)
	p.Builtin, p.BuiltinFixes, p.BuiltinFailed = why, fixes, failed
	in := newMapInput(p.World, cat)
	// The settings are stale when laid out for another line or Space Age setting.
	in.Stale = r.PostForm.Get(settingsShown) != "" && r.PostForm.Get("map_key") != in.MapKey
	f, files, ok := readMapForm(r.PostForm, kind, in)
	p.Form = newMapForm(p.World, f)
	p.CanPreview = s.previewer != nil
	return files, ok
}

// handleNewMapRefresh redraws step 4's settings for a changed preset or the
// reset; the browser swaps in only the parts that change.
func (s *server) handleNewMapRefresh(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	s.readNewMap(r, &p, kindRefresh)
	p.Form.clearErrors()
	status := http.StatusOK
	if r.PostForm.Get("fill") != "" {
		p.Unsaved = true
		if !fillFromExchange(&p.Form) {
			status = http.StatusBadRequest
		}
	}
	s.page(w, r, status, u.Username, p)
}

// fillFromExchange fills the settings from the posted map exchange string,
// which must be of the world's game line (SPEC 5.6). The string itself is
// not kept: the settings it gave are what is saved.
func fillFromExchange(f *NewMapForm) bool {
	res, ok := decodeExchange(&f.MapForm, f.Version, func(made, game string) i18n.Msg {
		return i18n.M("newmap.error.exchange_other_line", "version", made, "game", game)
	})
	if !ok {
		return false
	}
	filled := f.MapForm
	if !filled.fillFromFiles(f.Version, world.FavoriteFiles{MapGenSettings: res.MapGenSettings, MapSettings: res.MapSettings}) {
		f.ExchangeError = i18n.M("worlds.generate.error.exchange_unreadable")
		return false
	}
	f.MapForm = filled
	f.Exchange = ""
	rules, _ := mapgen.AchievementRules(f.Version)
	f.MapGen.markAchievements(rules)
	mapGen, _ := f.MapGen.file()
	f.reasons(f.Version, mapGen, nil, rules)
	return true
}

// handleNewMapSave saves step 4's map settings (SPEC 5.6). It takes no
// snapshot, as the world has no save yet (SPEC 11.3). A running or starting
// server is refused: its first start makes the map from what it read.
func (s *server) handleNewMapSave(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	files, ok := s.readNewMap(r, &p, kindGenerate)
	if !ok {
		status := http.StatusBadRequest
		if p.Form.Reset || p.Form.Refilled {
			status = http.StatusOK
		}
		s.page(w, r, status, u.Username, p)
		return
	}
	if !p.Builtin.IsZero() {
		// The world's own planets could not be read, so saving the built-in
		// ones would drop every setting of its mods' planets (SPEC 5.6).
		p.SaveError = i18n.M("newmap.error.builtin")
		p.SaveLinks = []NewMapLink{
			{ID: "newmap-retry", Path: newMapPath(p.World.ID), Label: i18n.M("newmap.link.retry")},
			{ID: "newmap-to-mods", Path: modsPath(p.World.ID), Label: i18n.M("newmap.link.mods")},
		}
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	msg, err := s.saveNewMap(r.Context(), actor(u), p.World, files, p.Form.MapForm)
	if err != nil {
		saved, failed := newMapPartial(err, files)
		if len(saved) == 0 || len(failed) == 0 {
			s.fail(w, r, "save the world's map settings", err)
			return
		}
		s.log.Error("save the world's map settings", "world", p.World.ID, "saved", saved, "failed", failed, "error", err)
		p.SaveError = i18n.M("newmap.error.partial", "saved", strings.Join(saved, ", "), "failed", strings.Join(failed, ", "))
		s.page(w, r, http.StatusInternalServerError, u.Username, p)
		return
	}
	if !msg.IsZero() {
		p.SaveError = msg
		if msg.Key == "newmap.error.running" { // the refusal while the server is up
			p.SaveLinks = []NewMapLink{{ID: "newmap-to-server", Path: PathServer, Label: i18n.M("newmap.link.server")}}
		}
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	// Finish ends the flow on the world's page, which says the world is Ready.
	http.Redirect(w, r, worldPath(p.World.ID)+"?"+setupDoneQuery+"=done", http.StatusSeeOther) //nolint:gosec // the id is a world Foreman found, a local path segment
}

// newMapRefusal words a refusal of a world's map settings as step 4 shows it,
// or is zero for an error that is not one (SPEC 5.6).
func newMapRefusal(err error) i18n.Msg {
	switch {
	case errors.Is(err, errNewMapServerUp):
		return i18n.M("newmap.error.running")
	case errors.Is(err, world.ErrBusy):
		return i18n.M("newmap.error.busy")
	case errors.Is(err, world.ErrMapMade), errors.Is(err, world.ErrNotNewMap):
		return i18n.M("newmap.why.made")
	case errors.Is(err, world.ErrWorldArchived):
		return i18n.M("newmap.why.archived")
	case errors.Is(err, world.ErrNewerFormat):
		return i18n.M("newmap.why.newer")
	}
	return i18n.Msg{}
}

// saveNewMap saves a world's map settings for step 4 and set_new_map, and
// records it (SPEC 5.6, 21). A refusal comes back as the message step 4
// shows; any other failure as the error. The server check runs under the
// world's lock, so a start cannot slip in between.
func (s *server) saveNewMap(ctx context.Context, by game.Actor, sum world.Summary, files world.NewMapFiles, f MapForm) (i18n.Msg, error) {
	id := sum.ID
	files.Idle = func() error { return newMapSaveIdle(s, id) }
	if err := s.worlds.SetNewMap(ctx, id, files); err != nil {
		if msg := newMapRefusal(err); !msg.IsZero() {
			return msg, nil
		}
		return i18n.Msg{}, err
	}
	s.audit(ctx, by, AuditNewMap, id, newMapDetail(f, sum.GameVersion))
	return i18n.Msg{}, nil
}

// newMapPartial names, from the writer's own account, the files a failed
// save of the map settings wrote and those it did not: they are written one
// at a time, so a fault part way leaves the first one saved (SPEC 5.6,
// 11.3). Both are empty unless the writer wrote one.
func newMapPartial(err error, files world.NewMapFiles) (saved, failed []string) {
	pw, ok := errors.AsType[*world.PartialWriteError](err)
	if !ok {
		return nil, nil
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{world.MapGenSettingsFile, files.MapGenSettings}, {world.MapSettingsFile, files.MapSettings}} {
		switch {
		case slices.Contains(pw.Written, f.name):
			saved = append(saved, f.name)
		case len(f.data) > 0:
			failed = append(failed, f.name)
		}
	}
	return saved, failed
}
