package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/factorioaccount"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// A world's mods pages (SPEC 9).
const (
	PathWorldMods = "/worlds/{id}/mods"
	PathModStatus = "/worlds/{id}/mods/status"
	PathModNotice = "/worlds/{id}/mods/notice"
	PathModSearch = "/worlds/{id}/mods/search"
	PathModPlan   = "/worlds/{id}/mods/plan"
	// PathModPlanRedraw takes the review page's answers and draws the plan
	// again, keeping them in the page's draft.
	PathModPlanRedraw = "/worlds/{id}/mods/plan/redraw"
	// PathModPlanOpen is the button's post of a review page that may have
	// been opened by another site (SPEC 14.7).
	PathModPlanOpen = "/worlds/{id}/mods/plan/open"
)

// ModPortal is what the mods pages ask the mod portal; *modportal.Client
// has it.
type ModPortal interface {
	mods.Portal
	Search(ctx context.Context, line, query string) ([]modportal.Hit, error)
	Lookup(ctx context.Context, line, name string) (modportal.Hit, error)
	Download(ctx context.Context, username, token string, r modportal.Release, dst *os.File, maxBytes int64) error
	// KnownMissing says the portal's cached answer is "no such mod"; it never asks the portal.
	KnownMissing(name string) bool
}

// accountFetcher downloads with the factorio.com account the service holds
// now, so a newly entered account works without a restart (SPEC 9.11).
type accountFetcher struct {
	account *factorioaccount.Service
	portal  ModPortal
	// limit is the mod upload limit, which also caps a download (SPEC 14.10).
	limit limitFunc
	// log records each failed download; nil logs nothing.
	log *slog.Logger
}

func (f accountFetcher) Download(ctx context.Context, r modportal.Release, dst *os.File) error {
	acct, src, _, err := f.account.Get(ctx)
	if err != nil {
		return err
	}
	if !canDownload(src) {
		return game.ErrNoModFetcher
	}
	err = f.portal.Download(ctx, acct.Username.Reveal(), acct.Token.Reveal(), r, dst, f.limit(ctx))
	if err != nil && f.log != nil {
		// Only a failure of the portal download is logged here. The release
		// text comes from the portal, so each part is cut short; no error
		// from the download carries the account's username or token (SPEC 14.10).
		f.log.Warn("download a mod", "mod", clipLogged(strings.TrimSuffix(r.FileName, "_"+r.Version+".zip")),
			"version", clipLogged(r.Version), "reason", clipLogged(err.Error()))
	}
	return err
}

// maxLoggedPortalText is the most bytes of portal-supplied text one log
// field holds.
const maxLoggedPortalText = 200

// clipLogged cuts s for the log, never inside a character, and marks the cut.
func clipLogged(s string) string {
	if cut, ok := cutUTF8(s, maxLoggedPortalText); ok {
		return cut + "…"
	}
	return s
}

func modsPath(id string) string { return worldURL(PathWorldMods, id) }

// planPath is the plan page for a request given as query values. Links
// into the review page carry the kind and at most one name, a favorite's
// id, or a draft's token; the page keeps the rest in the draft, so no
// address grows with the plan (SPEC 17).
func planPath(id string, q url.Values) string {
	return worldURL(PathModPlan, id) + "?" + q.Encode()
}

// kindPlanPath opens a plan of kind for one mod, or for every mod the kind
// covers when name is "": the saved picks of an install, every update.
func kindPlanPath(id string, kind mods.Kind, name string) string {
	q := url.Values{"kind": {string(kind)}}
	if name != "" {
		q.Set("name", name)
	}
	return planPath(id, q)
}

// draftPath is the review page drawn from a draft, with one change to it
// when more is given as a key and a value.
func draftPath(id, token string, more ...string) string {
	q := url.Values{draftField: {token}}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	return planPath(id, q)
}

// syncPath is the plan that matches a world's mods to the save that loads
// (SPEC 9.8, 7.11).
func syncPath(id string) string { return kindPlanPath(id, mods.KindSync, "") }

func (s *server) modRoutes() {
	s.mux.HandleFunc("GET "+PathWorldMods, s.requireUser(s.handleMods))
	s.mux.HandleFunc("GET "+PathModStatus, s.requireUser(s.handleModStatus))
	s.mux.HandleFunc("GET "+PathModNotice, s.requireUser(s.handleModNotice))
	s.mux.HandleFunc("GET "+PathModSearch, s.requireUser(s.handleModSearch))
	s.mux.HandleFunc("GET "+PathModPlan, s.requireUser(s.handlePlanForm))
	s.mux.HandleFunc("POST "+PathModPlan, s.requireUser(s.handlePlan))
	s.mux.HandleFunc("POST "+PathModPlanRedraw, s.requireUser(s.handlePlanRedraw))
	s.mux.HandleFunc("POST "+PathModPlanOpen, s.requireUser(s.handlePlanOpen))
	// Without script the plan the button draws stays at the button's
	// address, so a bookmark of it goes to the Mods tab, never a 405.
	s.mux.HandleFunc("GET "+PathModPlanOpen, s.requireUser(s.handlePlanOpenGet))
	s.mux.HandleFunc("POST "+PathModPlanGone, s.requireUser(s.handlePlanGone))
	s.modPlanRoutes()
	s.modFileRoutes()
	s.modSettingsRoutes()
}

// modsWorld finds the world in the path when Foreman can change its mods,
// or answers the request itself.
func (s *server) modsWorld(w http.ResponseWriter, r *http.Request, u store.User) (world.Summary, bool) {
	if s.planner == nil {
		s.notFound(w, r, u)
		return world.Summary{}, false
	}
	return s.findWorld(w, r, u)
}

// downloadsOn reports whether a factorio.com account is set, so mods can
// be downloaded (SPEC 9.11). A database failure counts as no account.
func (s *server) downloadsOn(ctx context.Context) bool {
	_, src, _, err := s.account.Get(ctx)
	if err != nil {
		s.log.Error("read the factorio.com account", "error", err)
		return false
	}
	return canDownload(src)
}

// canDownload reports whether an account from src can download mods: one
// from the environment or stored in the UI, not a missing or unreadable one
// (SPEC 9.11).
func canDownload(src factorioaccount.Source) bool {
	return src == factorioaccount.Env || src == factorioaccount.Stored
}

// accountLink is the account page, returning to back after saving.
func accountLink(back string) string {
	return PathAccount + "?" + url.Values{"return": {back}}.Encode()
}

// loadingSave is the save the game loads next: the chosen one, else the
// newest (SPEC 7.11); "" when the world has none.
func (s *server) loadingSave(id string) (string, error) {
	list, err := s.worlds.Saves(id)
	if err != nil {
		return "", err
	}
	if list.LoadSave != "" && slices.ContainsFunc(list.Saves, func(sv world.Save) bool { return sv.Name == list.LoadSave }) {
		return list.LoadSave, nil
	}
	if len(list.Saves) == 0 {
		return "", nil
	}
	return list.Saves[0].Name, nil
}

// ModsPage is a world's Mods tab (SPEC 9).
type ModsPage struct {
	// Restored says a restore begun here was done (restoredToast).
	Restored []Toast
	// UploadLimit is the mod upload limit in bytes, which the drop zone shows.
	UploadLimit uint64
	World       world.Summary
	Mods        []world.InstalledMod
	// NoAccount says mod downloads are off (SPEC 9.11).
	NoAccount bool
	// LoadSave is the save that loads, whose mods "Match" reads; "" for none.
	LoadSave string
	// SaveDiff is how the world's mods differ from LoadSave's; nil when
	// there is no save or Foreman cannot read it (SPEC 9.8, 9.9).
	SaveDiff *SaveDiff
	// HasSettings says the world has a mod-settings.dat to download.
	HasSettings bool
	Running     bool
	CountdownForm
	// Fingerprint is the mods folder the settings upload was offered for.
	Fingerprint   string
	UploadError   i18n.Msg
	SettingsError i18n.Msg
	// Busy, ServerLink and Working follow an action on the world, as the
	// world page does; Done, Failure and Undo say how a mod change of a
	// world that is not active ended (SPEC 17.9).
	Busy       i18n.Msg
	ServerLink bool
	Working    bool
	Done       i18n.Msg
	Failure    *Failure
	Undo       *Offer
	// Search is the empty results panel the typing fills; Plan is the
	// world's unfinished plan beside it (SPEC 9.1, 9.2).
	Search ModSearchPage
	Plan   PlanPanel
	// NoModSettings says step 3 of the guided Generate has nothing to set
	// (SPEC 5.6).
	NoModSettings bool
	// Generated says step 1 has just made the world (SPEC 5.6, 17.9).
	Generated bool
	// Ready says the world's map settings are saved, so its set-up is done
	// and the tab is the world's own (SPEC 5.6).
	Ready bool
}

// InFlow says the tab is step 2 of the guided Generate: the world has
// new_map and no save, and is not yet Ready (SPEC 5.6).
func (p ModsPage) InFlow() bool { return inFlow(p.World, p.Ready) }

// MapNote says a mod change on a Ready world ended well: step 4's controls
// come from the mods, so its saved settings may need a look (SPEC 5.6).
func (p ModsPage) MapNote() bool { return p.Ready && !p.Done.IsZero() }

// MapSettingsPath is step 4 of Generate, the Ready world's Change setup.
func (p ModsPage) MapSettingsPath() string { return newMapPath(p.World.ID) }

// Steps is the step bar with step 2 current.
func (p ModsPage) Steps() []FlowStep { return flowSteps(p.World.ID, flowStepMods, p.NoModSettings) }

// Back is the footer's way to step 1, the world's page.
func (p ModsPage) Back() FlowLink { return flowBack(p.Steps()) }

// NextPath is step 3, the mod settings, which passes on to the map
// settings when there is nothing to set.
func (p ModsPage) NextPath() string { return flowModSettingsPath(p.World.ID) }

// FlowNext is the footer's main button: the review of the plan while it
// has mods in it, otherwise step 3 (SPEC 5.6).
func (p ModsPage) FlowNext() FlowNext {
	if p.Plan.Step != nil {
		return *p.Plan.Step
	}
	return stepTwoNext(p.World.ID, 0, 0, false, p.NoModSettings)
}

// ShowSkip says the tab offers a way past the mods. After a mod change the
// result offers Next instead (SPEC 17.9).
func (p ModsPage) ShowSkip() bool { return p.InFlow() && p.Done.IsZero() }

// UploadZone and SettingsZone are the tab's two upload fields (DESIGN 7.10).
func (p ModsPage) UploadZone() DropZone {
	return DropZone{ID: "mod-file", Name: modUploadField, Label: i18n.M("mods.upload.label"),
		Accept: ".zip", MaxBytes: p.UploadLimit, Error: p.UploadError}
}

func (p ModsPage) SettingsZone() DropZone {
	return DropZone{ID: "settings-file", Name: settingsUploadField, Label: i18n.M("mods.settings.label", "file", i18n.Code(world.ModSettingsFile)),
		Accept: ".dat", MaxBytes: MaxSettingsUpload, Error: p.SettingsError, DescribedBy: "settings-file-help"}
}

// SettingsTabPath is the world's Settings tab, where Space Age is turned on
// or off for the built-in mods.
func (p ModsPage) SettingsTabPath() string { return settingsPath(p.World.ID) }

func (ModsPage) templateName() string { return "mods" }
func (ModsPage) navItem() string      { return PathWorlds }

func (p ModsPage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists the upload fields' errors.
func (p ModsPage) Problems() []Problem {
	return problems(Problem{"mod-file", p.UploadError}, Problem{"settings-file", p.SettingsError}, Problem{"countdown", p.CountdownError})
}

// Paths the tab links and posts to.
func (p ModsPage) Path() string         { return modsPath(p.World.ID) }
func (p ModsPage) StatusPath() string   { return worldURL(PathModStatus, p.World.ID) }
func (p ModsPage) SearchPath() string   { return worldURL(PathModSearch, p.World.ID) }
func (p ModsPage) SyncPath() string     { return syncPath(p.World.ID) }
func (p ModsPage) UploadPath() string   { return worldURL(PathModUpload, p.World.ID) }
func (p ModsPage) SettingsPath() string { return worldURL(PathModSettings, p.World.ID) }
func (p ModsPage) SavesPath() string    { return savesPath(p.World.ID) }
func (p ModsPage) AccountPath() string  { return accountLink(p.Path()) }
func (p ModsPage) Tabs() WorldTabs      { return worldTabs(p.World, "mods") }

// RowPath is the plan page for one mod and one change.
func (p ModsPage) RowPath(kind, name string) string {
	return kindPlanPath(p.World.ID, mods.Kind(kind), name)
}

// VersionSlot is the id of a row's place for Change version, which the
// portal status fills in when the portal has another release on the
// world's line.
func (ModsPage) VersionSlot(name string) string { return slotID("version", name) }

// UpdateSlot is the id of a row's place for its Update button, which the
// portal status fills in later.
func (ModsPage) UpdateSlot(name string) string { return slotID("update", name) }

// slotID is the id of a mod row's place for one kind of late content; the
// name is hashed so any mod name makes a valid id.
func slotID(kind, name string) string {
	sum := sha256.Sum256([]byte(name))
	return "mod-" + kind + "-" + hex.EncodeToString(sum[:6])
}

// Line is the world's game line, such as "2.0".
func (p ModsPage) Line() string { return mods.GameLine(p.World.GameVersion) }

// SettingsFile is the mod settings file's name.
func (ModsPage) SettingsFile() string { return world.ModSettingsFile }

// Rows are the table's mods: every mod but the built-in ones, which the
// line above the table names (SPEC 9.7).
func (p ModsPage) Rows() []world.InstalledMod {
	var out []world.InstalledMod
	for _, m := range p.Mods {
		if !m.BuiltIn {
			out = append(out, m)
		}
	}
	return out
}

// BuiltIns names the built-in mods that are on. They follow the world's
// Space Age flag (SPEC 9.7), which the pre-start check holds mod-list.json
// to, so the flag is read rather than a list the game has not written yet.
func (p ModsPage) BuiltIns() []string { return p.builtIns(true) }

// BuiltInsOff names the built-in mods that are off: the Space Age ones
// while Space Age is off.
func (p ModsPage) BuiltInsOff() []string { return p.builtIns(false) }

func (p ModsPage) builtIns(on bool) []string {
	spaceAge := world.SpaceAgeMods(p.World.GameVersion)
	var out []string
	for _, m := range p.Mods {
		if m.BuiltIn && (p.World.SpaceAge || !slices.Contains(spaceAge, m.Name)) == on {
			out = append(out, m.Name)
		}
	}
	return out
}

// ShowSettings says the tab offers mod-settings.dat: a world with only
// built-in mods has no settings to keep, unless it has the file or an
// upload of it was just refused.
func (p ModsPage) ShowSettings() bool {
	return len(p.Rows()) > 0 || p.HasSettings || !p.SettingsError.IsZero() || !p.CountdownError.IsZero()
}

// NoteSlot is the id of a row's place for what the portal says about the
// mod, which the portal status fills in later.
func (ModsPage) NoteSlot(name string) string { return slotID("note", name) }

// BuiltInVersion is the built-in mods' version, the game's own.
func (p ModsPage) BuiltInVersion() string {
	for _, m := range p.Mods {
		if m.BuiltIn {
			return m.Version
		}
	}
	return p.World.GameVersion
}

// HasSpaceAge says the world's game has Space Age, whose setting the
// built-in mods follow.
func (p ModsPage) HasSpaceAge() bool { return len(world.SpaceAgeMods(p.World.GameVersion)) > 0 }

// Enabled counts the table's mods that are on.
func (p ModsPage) Enabled() int {
	n := 0
	for _, m := range p.Rows() {
		if m.Enabled {
			n++
		}
	}
	return n
}

// PortalSlot is the id of a row's portal link, which the portal status
// takes away for a mod the portal does not have.
func (ModsPage) PortalSlot(name string) string { return slotID("portal", name) }

func (s *server) handleMods(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	// The result and whether an action runs are read together, so a page
	// that follows the change shows its result or waits for it, never
	// neither. They are read before the list, so the list is from after the
	// change, and before the status, so a page with the result never also
	// reloads itself away from it.
	work := s.worldWork(sum.ID)
	p, err := s.modsTab(r.Context(), sum, work)
	if err != nil {
		s.notFoundOrFail(w, r, u, "list mods", err)
		return
	}
	var res actionResult
	var ended bool
	flowNext := r.URL.RawQuery == strings.TrimPrefix(flowResultQuery, "?")
	if followsOwnAction(r) || flowNext {
		res, ended = work.run.Result, work.run.Ended
	}
	// Only the activity block polls; once the action ends the page reloads
	// whole, so the list is current. Any other htmx request, such as an
	// upload swapped in place following its redirect, wants the page.
	if activityPoll(r) && !p.Working {
		w.Header().Set("HX-Refresh", "true")
	}
	if ended {
		s.modsOutcome(&p, res, isAdmin(u), flowNext)
	}
	p.Restored = s.restoredToast(r)
	// Step 2's install has ended well: the guided Generate goes on to step
	// 3, which passes on to step 4 when it has nothing (SPEC 5.6).
	if flowNext && ended && !p.Working && res.Action == game.AuditMods && res.Err == nil && p.InFlow() {
		http.Redirect(w, r, p.NextPath(), http.StatusSeeOther) //nolint:gosec // a world Foreman found, a local path segment
		return
	}
	if r.URL.Query().Get(generatedQuery) != "" && p.InFlow() && p.Done.IsZero() {
		picks, err := s.store.ModPlan(r.Context(), sum.ID)
		p.Generated = err == nil && justMade(p.Mods, picks)
	}
	if !p.World.Newer && !p.World.Unreadable {
		if p.Plan, err = s.planPanel(r.Context(), sum, p.Path()); err != nil {
			s.fail(w, r, "read the mod plan", err)
			return
		}
		if r.URL.Query().Get("full") == "1" {
			p.Plan.Error = planFull()
		}
		p.Search = ModSearchPage{World: sum, Tab: true, Plan: p.Plan, Return: p.Path()}
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// modsPage reads the world's mods and what the tab offers, for a page
// that shows no action's result.
func (s *server) modsPage(ctx context.Context, sum world.Summary) (ModsPage, error) {
	return s.modsTab(ctx, sum, s.worldWork(sum.ID))
}

// modsTab reads the world's mods and what the tab offers. work is what runs
// on the world, read with the result the tab shows, so whether an action
// runs comes from that same reading, by the one rule the world's page and
// the delete check use too (SPEC 5.10, 9.13).
func (s *server) modsTab(ctx context.Context, sum world.Summary, work worldWork) (ModsPage, error) {
	p := ModsPage{World: sum, CountdownForm: s.countdownForm(ctx), UploadLimit: zoneLimit(s.modUploadLimit(ctx)), Ready: s.ready(ctx, sum)}
	if sum.Newer || sum.Unreadable {
		p.Working = work.working()
		return p, nil
	}
	list, err := s.worlds.Mods(sum.ID)
	if err != nil {
		return ModsPage{}, err
	}
	p.Mods = list
	if p.Fingerprint, err = s.worlds.ModsFingerprint(sum.ID); err != nil {
		return ModsPage{}, err
	}
	if p.LoadSave, err = s.loadingSave(sum.ID); err != nil {
		return ModsPage{}, err
	}
	if p.LoadSave != "" {
		// Only the save's header is read, so this is quick (SPEC 9.9). A save
		// Foreman cannot read leaves the offer to match as it is.
		if save, serr := s.worlds.SaveMods(sum.ID, p.LoadSave); serr == nil {
			d := compareSave(followSpaceAge(list, p.BuiltInsOff()), save)
			p.SaveDiff = &d
		} else {
			s.log.Warn("read the mods of the save", "world", sum.ID, "error", serr)
		}
	}
	p.HasSettings = s.hasModSettings(sum.ID)
	p.NoAccount = !s.downloadsOn(ctx)
	op := work.op
	p.Running = game.IsRunning(work.state)
	p.Busy = busyText(op, s.worldName)
	p.ServerLink = !p.Busy.IsZero() && (sum.Active || op.Switch != nil)
	p.Working = work.working()
	p.NoModSettings = s.noModSettings(sum.ID)
	return p, nil
}

// modsOutcome says how the last mod change of a world that is not active
// ended; the Server page says it for the active world (SPEC 17.9), apart
// from step 2's install in the guided Generate, whose Mods tab says it.
func (s *server) modsOutcome(p *ModsPage, res actionResult, admin, flowNext bool) {
	if p.World.Active && !flowNext || res.Action != game.AuditMods {
		return
	}
	p.Undo = modsUndo(p.World.ID, res, modsPath(p.World.ID))
	res.Mods.Titles = s.worlds.InstalledTitles(p.World.ID)
	if res.Err == nil {
		p.Done = modsDone(res.Mods, p.World.Name)
		return
	}
	// The mods are read only when the failed restart names one (SPEC 8.7).
	var installed []world.InstalledMod
	if startNamesMod(res.Err) {
		installed = s.installedMods(p.World.ID)
	}
	p.Failure = modFailure(res, p.World.ID, p.World.Name, s.game.Status(p.World.ID).State, p.Path(), admin, installed)
}

// portalTrouble logs a portal failure: an unreachable portal is the
// network's business, anything else Foreman's.
func (s *server) portalTrouble(what, id string, err error) {
	if errors.Is(err, modportal.ErrUnreachable) || errors.Is(err, context.Canceled) {
		s.log.Warn(what, "world", id, "error", err)
		return
	}
	s.log.Error(what, "world", id, "error", err)
}

// toasts: in the guided Generate, the Mods step says the world was just made
// (SPEC 5.6). It came from the address, so toast.js drops the parameter.
func (p ModsPage) toasts() []Toast {
	if p.InFlow() && p.Generated {
		return []Toast{{Text: i18n.M("mods.flow.generated", "name", p.World.Name), Drop: []string{generatedQuery}}}
	}
	return p.Restored
}
