package web

import (
	"context"
	"net/http"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modsettings"
	"github.com/toddawhittaker/foreman/internal/store"
)

// PathFlowModSettings is step 3 of the guided Generate: the startup settings
// of the world's mods, before the map settings they can change (SPEC 5.6).
const PathFlowModSettings = "/worlds/{id}/new-map/mod-settings"

// flowModSettingsPath is step 3 of the world id.
func flowModSettingsPath(id string) string { return newMapPath(id) + "/mod-settings" }

// flowSaveWait is how long a save waits for its mod change before it shows
// the change's progress on the Mods tab instead of going on to step 4.
var flowSaveWait = 30 * time.Second

// FlowModSettingsPage is step 3. It draws the mod settings page's form part
// with the startup settings only, posting back here (SPEC 5.6, 9.6).
type FlowModSettingsPage struct {
	ModSettingsPage
}

func (FlowModSettingsPage) templateName() string { return "flowmodsettings" }
func (FlowModSettingsPage) navItem() string      { return PathWorlds }

// Path is where the form posts and the retry goes.
func (p FlowModSettingsPage) Path() string { return flowModSettingsPath(p.World.ID) }

// FormPath is the form part, which can take a game run. A post there
// answers with step 3, the form read first, for a browser without script
// (SPEC 5.6, 9.6).
func (p FlowModSettingsPage) FormPath() string { return p.Path() + "/form" }

// SkipPath is step 4, the map settings.
func (p FlowModSettingsPage) SkipPath() string { return newMapPath(p.World.ID) }

// SkippedPath is step 4 when step 3 passes itself on, which says why.
func (p FlowModSettingsPage) SkippedPath() string { return skippedPath(p.World.ID) }

// WorldPath is the world's page, for the crumb.
func (p FlowModSettingsPage) WorldPath() string { return worldPath(p.World.ID) }

// Steps is the step bar with step 3 current.
func (p FlowModSettingsPage) Steps() []FlowStep {
	return flowSteps(p.World.ID, flowStepModSettings, false)
}

// Back is step 2, the Mods tab, in the form's footer.
func (p FlowModSettingsPage) Back() FlowLink { return flowBack(p.Steps()) }

// InFlow says the form's footer is the guided Generate's: Back, then Save.
func (FlowModSettingsPage) InFlow() bool { return true }

func (s *server) flowModSettingsRoutes() {
	s.mux.HandleFunc("GET "+PathFlowModSettings, s.requireUser(s.thisSiteOnly(fromThisSite, s.handleFlowModSettings)))
	// A definitions cache miss runs the game, as on the mod settings page,
	// so only a post reads the form: the page's script for the form part, a
	// browser without script for the page with the form in it (SPEC 14.7).
	s.mux.HandleFunc("GET "+PathFlowModSettings+"/form", s.requireUser(s.handleFlowModSettingsFormNav))
	s.handleLong("POST "+PathFlowModSettings+"/form", s.requireUser(s.handleFlowModSettingsRead))
	s.handleUpload("POST "+PathFlowModSettings, fixedLimit(MaxSettingsUpload), s.requireUser(s.handleFlowModSettingsSave))
}

// noModSettings says step 3 has nothing to set, without a game run: the
// world has only built-in mods, or its cached definitions have no startup
// setting shown. Until a run is cached the step stays (SPEC 5.6).
func (s *server) noModSettings(id string) bool {
	list, err := s.worlds.Mods(id)
	if err != nil {
		return false
	}
	modded := false
	for _, m := range list {
		if !m.BuiltIn {
			modded = true
		}
	}
	if !modded {
		return true
	}
	defs, ok := s.game.CachedModSettingDefs(id)
	return ok && !hasStartupSettings(defs)
}

// hasStartupSettings says a startup setting the form shows exists.
func hasStartupSettings(defs *game.ModSettingDefs) bool {
	for _, d := range defs.Defs {
		if d.Setting == modsettings.Startup && !d.Hidden {
			return true
		}
	}
	return false
}

// flowModSettingsPage is the step's form, startup settings only: the map
// settings of the mods wait for the world page (SPEC 5.6).
func (s *server) flowModSettingsPage(ctx context.Context, lang string, p NewMapPage) (FlowModSettingsPage, settingsState, error) {
	mp, st, err := s.modSettingsPage(ctx, lang, p.World, true)
	mp.NewMap = false
	return FlowModSettingsPage{mp}, st, err
}

// handleFlowModSettings shows step 3, whose form loads after it. A world
// with only built-in mods goes straight on to step 4. A browser without
// script posts for the form, and a request that cannot be told from
// another site's navigation gets a button to read it (SPEC 5.6, 14.7).
func (s *server) handleFlowModSettings(w http.ResponseWriter, r *http.Request, u store.User) {
	np, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	if np.NoModSettings {
		http.Redirect(w, r, skippedPath(np.World.ID), http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
		return
	}
	s.page(w, r, http.StatusOK, u.Username, FlowModSettingsPage{ModSettingsPage{World: np.World, AskFirst: !mayStartRun(r)}})
}

// handleFlowModSettingsRead reads step 3's form: the form part for the
// page's script, the page with the form in it for a browser without
// script. With no startup setting it sends the browser on to step 4. It is
// a post, so the cross-origin check keeps another site's page from
// starting the run (SPEC 5.6, 14.7).
func (s *server) handleFlowModSettingsRead(w http.ResponseWriter, r *http.Request, u store.User) {
	np, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	if np.NoModSettings {
		goOn(w, r, skippedPath(np.World.ID))
		return
	}
	p, ok := s.loadFlowModSettings(w, r, np)
	if !ok {
		return
	}
	if p.Empty() && p.RunError.IsZero() {
		goOn(w, r, p.SkippedPath())
		return
	}
	if isHTMX(r) {
		p.Fragment = true
		s.fragment(w, s.withWorldIcons(r, np.World.ID), p, "modsettings-form")
		return
	}
	s.page(w, s.withWorldIcons(r, np.World.ID), http.StatusOK, u.Username, p)
}

// goOn sends the browser to another page: the script's request through
// HX-Redirect, which loads the whole page, and a form's post through a
// redirect.
func goOn(w http.ResponseWriter, r *http.Request, to string) {
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
}

// handleFlowModSettingsFormNav sends a navigation to where the form is
// read, such as the language menu's way back from the page a post
// answered, to the page. It starts nothing (SPEC 14.7).
func (s *server) handleFlowModSettingsFormNav(w http.ResponseWriter, r *http.Request, u store.User) {
	np, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	http.Redirect(w, r, flowModSettingsPath(np.World.ID), http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
}

// loadFlowModSettings reads the form, as the mod settings page's form part
// does: a failure of Foreman's own still shows the retry.
func (s *server) loadFlowModSettings(w http.ResponseWriter, r *http.Request, np NewMapPage) (FlowModSettingsPage, bool) {
	p, _, err := s.flowModSettingsPage(r.Context(), localeOf(r).String(), np)
	if err != nil {
		if r.Context().Err() != nil {
			return p, false
		}
		s.log.Error("read the mod settings", "world", np.World.ID, "error", err)
		p = FlowModSettingsPage{ModSettingsPage{World: np.World, Loaded: true, HasFile: p.HasFile, RunError: i18n.M("mods.settings.edit.run.failed")}}
	}
	return p, true
}

// handleFlowModSettingsSave writes the changed startup settings as one mod
// change, as the mod settings page does (SPEC 9.6, 9.13), then goes on to
// step 4, whose planets now follow them. A change that outlasts
// flowSaveWait shows its progress on the Mods tab.
func (s *server) handleFlowModSettingsSave(w http.ResponseWriter, r *http.Request, u store.User) {
	np, ok := s.newMapWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	countdown, stop := s.readCountdown(r)
	p, st, err := s.flowModSettingsPage(r.Context(), localeOf(r).String(), np)
	if err != nil {
		s.fail(w, r, "read the mod settings", err)
		return
	}
	r = s.withWorldIcons(r, np.World.ID)
	changes, status := s.checkModSettingsSave(r, &p.ModSettingsPage, countdown)
	if status != 0 {
		s.page(w, r, status, u.Username, p)
		return
	}
	if len(changes) == 0 {
		http.Redirect(w, r, p.SkipPath(), http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
		return
	}
	op, err := modSettingsOp(p.ModSettingsPage, st, changes)
	if err != nil {
		s.fail(w, r, "write the changed mod settings", err)
		return
	}
	done := make(chan actionResult, 1)
	act := s.modAction(p.World.ID, actor(u), op, stop, "", modResult{Retry: p.Path()})
	if !s.runs.runOn([]string{p.World.ID}, true, func(ctx context.Context) actionResult {
		res := act(ctx)
		done <- res
		return res
	}) {
		s.page(w, r, http.StatusServiceUnavailable, "", ErrorPage{Status: http.StatusServiceUnavailable, Detail: i18n.M("server.shutting_down")})
		return
	}
	progress := modResultPath(p.World)
	timer := time.NewTimer(flowSaveWait)
	defer timer.Stop()
	select {
	case res := <-done:
		if res.Err == nil {
			progress = p.SkipPath()
		}
	case <-timer.C:
	case <-r.Context().Done():
		return
	}
	http.Redirect(w, r, progress, http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
}
