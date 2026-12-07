package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/savefile"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

func (s *server) handlePlanForm(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	// A plan asks the portal about every mod it names, so another site's
	// page may not make a signed-in browser ask for one; nor may it make
	// drafts, which would push out the admin's own. A request that may be
	// another site's gets the page with a button that posts for the plan,
	// which only this site's page can do (SPEC 14.7, 14.10).
	// An address with no query, or one too long to have come from
	// Foreman's own link, has nothing the button could post, so it is a bad
	// request rather than a page that asks for a press it cannot take.
	passed := s.takesDraftPass(r, u, sum.ID)
	proven := mayStartRun(r)
	if !proven && !passed {
		if raw := r.URL.RawQuery; raw == "" || len(raw) > maxAddress {
			s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
			return
		}
		p := ModPlanPage{World: sum, Ready: s.ready(r.Context(), sum), Error: i18n.M("mods.plan.ask_first"), AskFirst: true, AskQuery: r.URL.RawQuery}
		s.page(w, r, http.StatusOK, u.Username, p)
		return
	}
	q := r.URL.Query()
	if !proven {
		// A load the draft's one pass let through reads the draft and
		// changes nothing, so neither a change nor a fresh expiry can be
		// asked for by an address alone.
		for _, k := range []string{"removed", alsoDisableField, alsoRemoveField, "fixed"} {
			q.Del(k)
		}
	}
	s.drawPlan(w, r, u, sum, q, !proven)
}

// takesDraftPass reports whether a plan address that carries no
// Sec-Fetch-Site names a draft of the signed-in user for this world that
// still holds its one pass, and spends it. Only a post that has passed the
// cross-origin check and sends the person on to the plan gives a draft its
// pass (keptPlanPath), so over plain HTTP that post lands on the plan rather
// than its button. The pass is spent on that load: the same address loaded
// again, from history, a pasted link or another site's page, gets the
// button like any request that proves nothing. Any load of the address
// spends the pass, even one that passes by its headers, as htmx's or one
// over HTTPS does, so no pass is left open behind it. A request a browser
// marks cross-site or same-site gets the button even with the pass (SPEC
// 14.10).
func (s *server) takesDraftPass(r *http.Request, u store.User, worldID string) bool {
	token := r.URL.Query().Get(draftField)
	took := token != "" && s.drafts.takePass(token, u.ID, worldID)
	return took && r.Header.Get("Sec-Fetch-Site") == ""
}

// keptPlanPath is the plan address q asks for, drawn from a draft kept now
// for u with its one pass, and with q's one-time notes. A post that has
// passed the cross-origin check and sends the person on to the plan
// answers with it, so the plan's next load passes takesDraftPass (SPEC
// 14.10). Working the
// entry form out reads only the store and the favorites, never the portal.
func (s *server) keptPlanPath(ctx context.Context, u store.User, worldID string, q url.Values) string {
	f, _, ok := s.entryForm(ctx, u, worldID, q)
	if !ok {
		return planPath(worldID, q)
	}
	var notes []string
	for _, k := range []string{generatedQuery, importedQuery} {
		if q.Has(k) {
			notes = append(notes, k, q.Get(k))
		}
	}
	return draftPath(worldID, s.drafts.keepPass("", u.ID, worldID, f), notes...)
}

// handlePlanOpen is the button of a review page that may have been opened
// by another site: it posts the address the page was opened at, and a post
// passes the cross-origin check only from Foreman's own pages (SPEC 14.7).
// With script the button posts in place, and the answer puts the plan's
// own address in the bar (drawPlan), so a reload or a bookmark asks for
// the plan again rather than posting.
func (s *server) handlePlanOpen(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	raw := r.PostForm.Get(askQueryField)
	q, err := url.ParseQuery(raw)
	if raw == "" || len(raw) > maxAddress || err != nil {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
		return
	}
	s.drawPlan(w, r, u, sum, q, false)
}

// handlePlanOpenGet sends a load of the button's address to the Mods tab.
func (s *server) handlePlanOpenGet(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	http.Redirect(w, r, modsPath(sum.ID), http.StatusSeeOther) //nolint:gosec // a local path under this world's mods pages
}

// drawPlan works out and shows the plan a link asks for in q. readOnly,
// for a load a draft's pass let through, leaves the draft as it was, its
// expiry too (SPEC 14.10).
func (s *server) drawPlan(w http.ResponseWriter, r *http.Request, u store.User, sum world.Summary, q url.Values, readOnly bool) {
	f, lost, ok := s.entryForm(r.Context(), u, sum.ID, q)
	if !ok {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
		return
	}
	token := q.Get(draftField)
	p := s.planPage(r.Context(), sum, f, s.carriedCountdown(r.Context(), q))
	if readOnly && !lost {
		p.Draft = token
	} else {
		p.Draft = s.drafts.keep(token, u.ID, sum.ID, p.Form)
	}
	p.DraftLost = lost
	p.Generated = q.Get(generatedQuery) != ""
	p.Imported = q.Get(importedQuery) != ""
	p.Arrived = arrived(r)
	// The button's post, sent in place, leaves the plan's own address in
	// the bar instead of the post's.
	if r.Method == http.MethodPost && isHTMX(r) {
		w.Header().Set("HX-Replace-Url", p.DraftPath())
	}
	// htmx swaps only a 2xx answer, so a plan htmx draws, from another
	// page, by its button or as a redraw of its own fix or remove link,
	// answers 200 even with a conflict or a portal failure, which the page
	// itself shows. A redraw shows none of the page's one-time toasts.
	if isHTMX(r) {
		p.Redraw = planRedraw(r)
		s.page(w, r, http.StatusOK, u.Username, p)
		return
	}
	s.page(w, r, planStatus(p), u.Username, p)
}

// entryForm is the plan a link asks for: a draft with at most one change
// to it, a favorite's mods, the saved picks, or a kind and one name. A
// draft that is gone, as after it expired or Foreman restarted, starts
// again from the saved picks, and lost says so.
func (s *server) entryForm(ctx context.Context, u store.User, worldID string, q url.Values) (f planForm, lost, ok bool) {
	if token := q.Get(draftField); token != "" {
		f, ok := s.drafts.get(token, u.ID, worldID)
		if !ok {
			return s.picksForm(ctx, worldID), true, true
		}
		switch {
		case q.Has("removed"):
			f.Removed = q.Get("removed")
			if slices.Contains(f.Names, f.Removed) && !slices.Contains(f.Dropped, f.Removed) {
				f.Dropped = append(f.Dropped, f.Removed)
			}
			f.Names = slices.DeleteFunc(f.Names, func(n string) bool { return n == f.Removed })
		case q.Has(alsoDisableField):
			f.AlsoDisable = alsoAdd(&f, f.AlsoDisable, q.Get(alsoDisableField), q.Has("fixed"))
		case q.Has(alsoRemoveField):
			f.AlsoRemove = alsoAdd(&f, f.AlsoRemove, q.Get(alsoRemoveField), q.Has("fixed"))
		}
		return f, false, true
	}
	if id := q.Get(favoriteQuery); id != "" {
		return s.favoriteForm(ctx, worldID, id)
	}
	f, ok = readPlanForm(q)
	if ok && f.Kind == mods.KindInstall && len(f.Names) == 0 {
		return s.picksForm(ctx, worldID), false, true
	}
	return f, false, ok
}

// alsoAdd adds a conflict's fix to list once, so a reload of its link
// changes nothing, and marks it Fixed for the announcer when fixed.
func alsoAdd(f *planForm, list []string, name string, fixed bool) []string {
	if fixed {
		f.Fixed = name
	}
	if name == "" || slices.Contains(list, name) || len(f.AlsoDisable)+len(f.AlsoRemove) >= store.MaxModPlanNames {
		return list
	}
	return append(list, name)
}

// newInstallForm is an install plan with nothing chosen yet.
func newInstallForm() planForm {
	return planForm{Kind: mods.KindInstall, Choices: map[string]mods.ChoiceKind{}, Confirmed: map[string]bool{}, Versions: map[string]string{}}
}

// continuePath is where an Unfinished world's Continue opens: step 2 while
// it has saved mod picks that are not installed, then step 3 while the
// world has neither saved mod settings nor saved map settings, which passes
// on to step 4 when no mod has a startup setting, otherwise step 4 (SPEC
// 5.6, 9.14). A pick installed another way, such as an upload, is not work that
// remains. A picks table that cannot be read opens step 2, which shows them.
func (s *server) continuePath(ctx context.Context, sum world.Summary) string {
	picks, err := s.store.ModPlan(ctx, sum.ID)
	if err != nil {
		s.log.Warn("read the mod plan", "world", sum.ID, "error", err)
		return modsPath(sum.ID)
	}
	installed := s.installedNames(sum.ID)
	for _, m := range picks {
		if !installed[m.Name] {
			return modsPath(sum.ID)
		}
	}
	// A saved settings file means step 3 is done; saved map settings mean
	// step 3 was passed, done or skipped.
	if s.noModSettings(sum.ID) || s.hasModSettings(sum.ID) || s.mapSettingsSaved(ctx, sum.ID) {
		return newMapPath(sum.ID)
	}
	return flowModSettingsPath(sum.ID)
}

// picksForm installs the world's saved picks (SPEC 9.14).
func (s *server) picksForm(ctx context.Context, id string) planForm {
	f := newInstallForm()
	picks, err := s.store.ModPlan(ctx, id)
	if err != nil {
		s.log.Warn("read the mod plan", "world", id, "error", err)
	}
	for _, m := range picks {
		f.Names = append(f.Names, m.Name)
		if m.Version != "" {
			f.Versions[m.Name] = m.Version
		}
	}
	return f
}

// favoritePins are a favorite's pinned versions by mod name when a world on
// gameVersion takes them: only on the favorite's game line, and only from a
// game version this Foreman supports (SPEC 5.12). Otherwise none.
func favoritePins(fav world.Favorite, gameVersion string) map[string]string {
	pins := map[string]string{}
	favLine, known := mapgen.Line(fav.GameVersion)
	if !known || !world.SupportedGameVersion(fav.GameVersion) || favLine != mods.GameLine(gameVersion) {
		return pins
	}
	for _, m := range fav.Mods {
		if m.Version != "" {
			pins[m.Name] = m.Version
		}
	}
	return pins
}

// savePins saves the versions an install review chose with the world's
// picks, so the review opened again without its draft pins them too; a mod
// left on "newest" clears its pin, and a mod that is not a pick is left out
// (SPEC 9.14). A failure only loses the pins, so it is logged.
func (s *server) savePins(ctx context.Context, worldID string, f planForm) {
	if f.Kind != mods.KindInstall {
		return
	}
	pins := make(map[string]string, len(f.Names))
	for _, n := range f.Names {
		pins[n] = f.Versions[n]
	}
	if err := s.store.SetModPlanVersions(ctx, worldID, pins); err != nil {
		s.log.Warn("save the review's versions with the picks", "world", worldID, "error", err)
	}
}

// favoriteForm is the review a favorite's link opens: the world's saved
// picks with their pins, which Generate saved from the favorite, so the
// picks are the one source of versions. The favorite adds only the note
// that its game version is one this Foreman does not support, so each mod
// gets the newest that fits (SPEC 5.12, 9.14). A favorite that is gone
// leaves the picks without the note.
func (s *server) favoriteForm(ctx context.Context, worldID, id string) (planForm, bool, bool) {
	f := s.picksForm(ctx, worldID)
	if s.favorites == nil {
		return f, false, true
	}
	fav, _, err := s.favorites.Get(id)
	if err != nil {
		return f, false, true
	}
	if _, known := mapgen.Line(fav.GameVersion); !known || !world.SupportedGameVersion(fav.GameVersion) {
		f.FavoriteVersion = fav.GameVersion
	}
	return f, false, true
}

// handlePlanRedraw takes the review page's answers, keeps them in its
// draft and draws the plan again: in place with script, and without it
// through the draft's address, so a reload asks nothing again.
func (s *server) handlePlanRedraw(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	f, ok := s.postedForm(u, sum, r.PostForm)
	if !ok {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
		return
	}
	s.savePins(r.Context(), sum.ID, f)
	f.Added = tickedOffer(r.Header.Get("HX-Trigger"), f.Optional)
	f.Versioned = versionedMod(r.Header.Get("HX-Trigger"), f.Names)
	token := r.PostForm.Get(draftField)
	if !isHTMX(r) {
		token = s.drafts.keepPass(token, u.ID, sum.ID, f)
		var more []string
		if c := r.PostForm.Get("countdown"); c != "" && len(c) <= maxCountdownField {
			more = []string{"countdown", c}
		}
		http.Redirect(w, r, draftPath(sum.ID, token, more...), http.StatusSeeOther) //nolint:gosec // a local path under this world's mods pages
		return
	}
	p := s.planPage(r.Context(), sum, f, s.carriedCountdown(r.Context(), r.PostForm))
	p.Draft, p.Redraw = s.drafts.keep(token, u.ID, sum.ID, p.Form), true
	s.page(w, r, http.StatusOK, u.Username, p)
}

// tickedOffer is the offer whose box, named by its id in trigger, is
// ticked in optional; "" when the redraw came from anything else.
func tickedOffer(trigger string, optional []string) string {
	for _, n := range optional {
		if trigger != "" && modID(n, "optional") == trigger {
			return n
		}
	}
	return ""
}

// versionedMod is the asked mod whose version list is the trigger, or "".
func versionedMod(trigger string, names []string) string {
	for _, n := range names {
		if trigger != "" && modID(n, "version") == trigger {
			return n
		}
	}
	return ""
}

// carriedCountdown is the stop countdown a plan page shows: the one v
// carries from the page before, or Foreman's default when it carries none.
func (s *server) carriedCountdown(ctx context.Context, v url.Values) CountdownForm {
	f := s.countdownForm(ctx)
	if c := v.Get("countdown"); c != "" {
		f.Countdown = c
	}
	return f
}

// maxCountdownField bounds the countdown a redraw's address carries; a
// real one is a few digits.
const maxCountdownField = 8

// postedForm reads the review page's form; what only the draft holds
// comes from it.
func (s *server) postedForm(u store.User, sum world.Summary, v url.Values) (planForm, bool) {
	f, ok := readPlanForm(v)
	if !ok {
		return planForm{}, false
	}
	if d, ok := s.drafts.get(v.Get(draftField), u.ID, sum.ID); ok {
		f.FavoriteVersion, f.Dropped = d.FavoriteVersion, d.Dropped
	}
	return f, true
}

func planStatus(p ModPlanPage) int {
	switch {
	case !p.Error.IsZero():
		return http.StatusBadGateway
	case len(p.Plan.Conflicts) > 0:
		return http.StatusConflict
	}
	return http.StatusOK
}

// planPage works out the plan for f now. A failure to do so is in Error.
func (s *server) planPage(ctx context.Context, sum world.Summary, f planForm, form CountdownForm) ModPlanPage {
	p := ModPlanPage{World: sum, Ready: s.ready(ctx, sum), Form: f, CountdownForm: form, ConfirmErrors: map[string]i18n.Msg{}, UploadLimit: zoneLimit(s.modUploadLimit(ctx))}
	st := s.game.Status(sum.ID)
	p.Running = game.IsRunning(st.State)
	if !p.Running {
		if run, ok := s.worlds.ModRunSnapshot(sum.ID); ok {
			p.RunSnapshot = run.TakenAt
		}
	}
	p.Busy = busyText(st.Operation, s.worldName)
	p.NoAccount = !s.downloadsOn(ctx)
	if sum.Newer || sum.Unreadable {
		p.Error = i18n.M("mods.error.unreadable")
		return p
	}
	req, err := s.planRequest(sum.ID, &p)
	if err == nil {
		p.Plan, p.Fingerprint, err = s.planner.Plan(ctx, sum.ID, req)
	}
	if err != nil {
		p.Error, p.Retry = s.planError(sum.ID, err), true
		return p
	}
	p.Drops = s.planDrops(ctx, sum.ID, p.Plan, p.Running)
	if p.Have, err = s.worlds.Mods(sum.ID); err != nil {
		s.log.Warn("list the mods for the plan's fixes", "world", sum.ID, "error", err)
	}
	p.Hash = mods.HashPlan(p.Plan, p.Drops)
	p.facts = s.planFacts(ctx, p)
	return p
}

// planFacts gathers each mod's title, and the details of the offered ones,
// from info.json and then the portal (SPEC 9.2, 9.15). The plan has already
// looked up the mods it changes, so those come from the portal client's
// cache. An offered mod may be one the plan never asked about, so at most
// store.MaxModPlanNames offered mods are asked for; the rest show by title
// alone, or by name (SPEC 9.2).
func (s *server) planFacts(ctx context.Context, p ModPlanPage) map[string]ModFacts {
	out := map[string]ModFacts{}
	installed := map[string]world.InstalledMod{}
	for _, m := range p.Have {
		installed[m.Name] = m
		out[m.Name] = ModFacts{Title: m.Title, Version: m.Version}
	}
	// Details are a help, not the plan: a slow portal leaves them out
	// rather than holding the page.
	ctx, cancel := context.WithTimeout(ctx, planFactsWait)
	defer cancel()
	seen := map[string]bool{}
	// pick lists the names not seen yet that the portal may have, at most
	// limit of them (no limit when limit < 0).
	pick := func(limit int, names ...string) []string {
		var got []string
		for _, n := range names {
			if n == "" || seen[n] || builtinName(n) || installed[n].Local {
				continue
			}
			if limit >= 0 && len(got) >= limit {
				break
			}
			seen[n] = true
			got = append(got, n)
		}
		return got
	}
	var mine []string
	for _, c := range p.Plan.Changes {
		mine = append(mine, c.Name, c.Why.Of)
	}
	offers := slices.Concat(p.Plan.Optional, p.Plan.Orphans)
	var offered, of []string
	for _, o := range offers {
		offered, of = append(offered, o.Name), append(of, o.Of)
	}
	plan := pick(-1, slices.Concat(p.Form.Names, mine)...)
	asked := pick(store.MaxModPlanNames, offered...)
	why := pick(store.MaxModPlanNames, of...)
	// A ticked offer is also one of the plan's changes, so it is looked up
	// with the plan's mods; it still gets an offer's details.
	isOffer := map[string]bool{}
	for _, n := range offered {
		isOffer[n] = true
	}
	for _, names := range [][]string{slices.Concat(plan, why), asked} {
		for name, r := range s.portal.Mods(ctx, names) {
			if r.Err != nil {
				continue
			}
			out[name] = modFacts(out[name], r.Mod)
			if isOffer[name] {
				_, have := installed[name]
				out[name] = offerFacts(out[name], r.Mod, p, have)
			}
		}
	}
	return out
}

// planFactsWait bounds the portal lookups for the review page's details.
var planFactsWait = 3 * time.Second

// modFacts adds the portal's word on a mod to what info.json gave.
func modFacts(f ModFacts, m modportal.Mod) ModFacts {
	f.OnPortal = true
	if f.Title == "" {
		f.Title = m.Title
	}
	return f
}

// offerFacts adds an offered mod's summary and the release it would
// install, or has installed, with that release's date.
func offerFacts(f ModFacts, m modportal.Mod, p ModPlanPage, installed bool) ModFacts {
	f.Summary = world.CutText(world.CleanText(m.Summary), maxPortalSummary)
	want := f.Version
	if c := slices.IndexFunc(p.Plan.Changes, func(c mods.Change) bool { return c.Name == m.Name }); c >= 0 && p.Plan.Changes[c].To != "" {
		want = p.Plan.Changes[c].To
	}
	if !installed && want == "" {
		if r := m.Newest(p.Line(), nil); r != nil {
			want = r.Version
		}
	}
	f.Version = want
	for _, r := range m.Releases {
		if r.Version == want {
			f.Released = r.ReleasedAt
		}
	}
	return f
}

// maxPortalSummary bounds a portal summary on the review page; it is
// untrusted.
const maxPortalSummary = 300

// planDrops lists the plan's dropped mods, leaving out unresolved mods,
// which have their own box. A save that cannot be read drops nothing here;
// the pre-start check reports it.
func (s *server) planDrops(ctx context.Context, id string, plan mods.Plan, running bool) []string {
	drops, err := s.planner.SaveDrops(ctx, id, plan, running)
	if err != nil {
		s.log.Warn("read the mods of the save that loads", "world", id, "error", err)
		return nil
	}
	return slices.DeleteFunc(drops, func(n string) bool {
		return slices.ContainsFunc(plan.Unresolved, func(u mods.Unresolved) bool { return u.Name == n })
	})
}

// errStagedGone says an uploaded zip is no longer waiting, as after a
// restart of Foreman.
var errStagedGone = errors.New("the uploaded mod zip is gone")

// planRequest builds the resolver's request from the form, reading a
// sync's save and an uploaded zip's info.json again.
func (s *server) planRequest(id string, p *ModPlanPage) (mods.Request, error) {
	req, err := s.kindRequest(id, p)
	req.AlsoDisable, req.AlsoRemove = p.Form.AlsoDisable, p.Form.AlsoRemove
	return req, err
}

// kindRequest is the request for the form's kind of change.
func (s *server) kindRequest(id string, p *ModPlanPage) (mods.Request, error) {
	f := &p.Form
	var up *world.ModInfo
	if f.Staged != "" {
		info, err := s.stagedInfo(f.Staged)
		if err != nil {
			return mods.Request{}, err
		}
		p.Uploaded = info
		up = &info
	}
	switch f.Kind {
	case mods.KindUpload:
		if up == nil {
			return mods.Request{}, errStagedGone
		}
		return mods.Request{Kind: mods.KindUpload, Upload: up, Optional: f.Optional, Declined: f.Declined}, nil
	case mods.KindSync:
		if f.Save == "" {
			save, err := s.loadingSave(id)
			if err != nil {
				return mods.Request{}, err
			}
			if save == "" {
				return mods.Request{}, world.ErrNoSaves
			}
			f.Save = save
		}
		// Upload is the default choice, so a staged zip answers its mod
		// unless another choice was made.
		if _, chose := f.Choices[p.Uploaded.Name]; up != nil && !chose {
			f.Choices[up.Name] = mods.ChoiceUpload
		}
		choices := map[string]mods.Choice{}
		for name, kind := range f.Choices {
			c := mods.Choice{Kind: kind, Confirmed: f.Confirmed[name]}
			if kind == mods.ChoiceUpload && up != nil && up.Name == name {
				c.Upload = up
			}
			choices[name] = c
		}
		req, err := s.planner.SyncRequest(id, f.Save, choices)
		req.Optional = f.Optional
		return req, err
	}
	return mods.Request{Kind: f.Kind, Names: f.Names, Optional: f.Optional, Declined: f.Declined, Kept: f.Kept, Versions: f.Versions}, nil
}

// planError words why no plan could be made.
func (s *server) planError(id string, err error) i18n.Msg {
	switch {
	case errors.Is(err, modportal.ErrUnreachable):
		s.portalTrouble("make a mod plan", id, err)
		return i18n.M("mods.error.portal")
	case errors.Is(err, errStagedGone):
		return i18n.M("mods.error.staged_gone")
	case errors.Is(err, world.ErrModZip), errors.Is(err, world.ErrModName), errors.Is(err, world.ErrModTooBig):
		return modZipError(err)
	case errors.Is(err, world.ErrNoSaves):
		return i18n.M("mods.error.no_save")
	case errors.Is(err, world.ErrSaveNotFound):
		return i18n.M("mods.error.save_gone")
	}
	if status, msg := worldError(err); status != http.StatusInternalServerError && !msg.IsZero() {
		return msg
	}
	for _, e := range []error{savefile.ErrNotZip, savefile.ErrNoLevelData, savefile.ErrFormat, savefile.ErrTruncated} {
		if errors.Is(err, e) {
			return i18n.M("mods.error.save_unreadable")
		}
	}
	s.log.Error("make a mod plan", "world", id, "error", err)
	return i18n.M("mods.error.plan")
}

// handlePlan applies a plan the admin confirmed. It recomputes the plan
// first; when that is not the plan shown, or the mods folder moved on, it
// applies nothing and shows the new plan (SPEC 9.14, 17.8).
func (s *server) handlePlan(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	f, ok := s.postedForm(u, sum, r.PostForm)
	if !ok {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
		return
	}
	form, stop := s.readCountdown(r)
	p := s.planPage(r.Context(), sum, f, form)
	p.Draft = s.drafts.keep(r.PostForm.Get(draftField), u.ID, sum.ID, p.Form)
	if !p.Running {
		p.CountdownError = i18n.Msg{}
	}
	switch {
	case !p.Error.IsZero():
		s.page(w, r, http.StatusBadGateway, u.Username, p)
		return
	case p.Hash != f.Hash || p.Fingerprint != f.Fingerprint:
		p.Changed, p.CountdownForm = true, CountdownForm{Countdown: form.Countdown}
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	p.confirmProblems(f)
	if len(p.Problems()) > 0 {
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	if !p.CanApply() {
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	op, unused, err := s.planOp(p, f)
	if err != nil {
		s.fail(w, r, "turn the plan into a change", err)
		return
	}
	// The installed picks leave the saved ones and every change clears the
	// pins it makes stale; a refused request keeps them all (SPEC 9.14).
	settle := func(ctx context.Context) { s.settlePicks(ctx, sum.ID, f, p.Plan.Changes) }
	if p.StepFoot() {
		// Step 2's install: the Mods tab shows its progress, then goes on
		// to step 3 (SPEC 5.6). The active world too, as a first world is:
		// the wizard lands where its button says, not on the Server page.
		s.beginTo(w, r, modsPath(sum.ID)+flowResultQuery, []string{sum.ID}, true, s.modActionThen(sum.ID, actor(u), op, stop, unused, p.shownResult(), settle))
		return
	}
	s.applyModsThen(w, r, u, sum, op, stop, unused, p.shownResult(), settle)
}

// confirmProblems marks the boxes the plan needs that f leaves unticked:
// each "continue without" and the drops (SPEC 9.4, 9.10).
func (p *ModPlanPage) confirmProblems(f planForm) {
	for _, un := range p.Plan.Unresolved {
		if un.Choice != nil && un.Choice.Kind == mods.ChoiceWithout && !un.Choice.Confirmed {
			p.ConfirmErrors[un.Name] = i18n.M("mods.unresolved.confirm_missing", "mod", un.Name)
		}
	}
	if len(p.Drops) > 0 && !f.DropsConfirmed {
		p.DropsError = dropsMissing(p.Drops)
	}
}

// planOp turns a confirmed plan into the controller's mod change. unused is
// a staged zip the plan does not use, removed once the change ends.
func (s *server) planOp(p ModPlanPage, f planForm) (op game.ModOp, unused string, err error) {
	installed, err := s.worlds.Mods(p.World.ID)
	if err != nil {
		return game.ModOp{}, "", fmt.Errorf("list mods: %w", err)
	}
	staged := ""
	if p.UsesUpload() {
		staged = f.Staged
	}
	downloads, change, err := mods.ToChange(p.Plan, installed, staged)
	if err != nil {
		return game.ModOp{}, "", err
	}
	op = game.ModOp{Change: change, Fingerprint: p.Fingerprint, Summary: planSummary(p.Plan)}
	// A save's mod the admin chose to go on without is dropped knowingly too.
	confirmed := slices.Clone(p.Drops)
	for _, un := range p.Plan.Unresolved {
		if un.Choice != nil && un.Choice.Kind == mods.ChoiceWithout && un.Choice.Confirmed {
			confirmed = append(confirmed, un.Name)
		}
	}
	op.ConfirmedDrops = confirmed
	for _, d := range downloads {
		op.Downloads = append(op.Downloads, game.ModDownload{Mod: d.Name, Release: d.Release})
	}
	// A zip the plan does not use is not kept waiting.
	if staged == "" {
		unused = f.Staged
	}
	return op, unused, nil
}

// shownResult is what the result says changed. Trying again opens this
// plan anew, unless it used the uploaded zip.
func (p ModPlanPage) shownResult() modResult {
	shown := modResult{Changes: p.Plan.Changes}
	if !p.UsesUpload() {
		shown.Retry, shown.RetryPlan = p.DraftPath(), true
	}
	return shown
}

// settlePicks updates the saved picks once a change has gone through. Every
// change, an install's dependencies included, clears the pin of each mod
// whose release it set, so a later review does not go back to the old pin.
// An install's named mods then leave the picks, and so do the mods its
// review took out, which the admin turned down (SPEC 5.12, 9.14).
func (s *server) settlePicks(ctx context.Context, id string, f planForm, changes []mods.Change) {
	pins := map[string]string{}
	for _, c := range changes {
		switch c.Action {
		case mods.ActInstall, mods.ActUpgrade, mods.ActDowngrade:
			pins[c.Name] = ""
		}
	}
	if err := s.store.SetModPlanVersions(ctx, id, pins); err != nil {
		s.log.Warn("clear the pins of changed mods", "world", id, "error", err)
	}
	if f.Kind != mods.KindInstall {
		return
	}
	for _, name := range slices.Concat(f.Names, f.Dropped) {
		if err := s.store.RemoveModPlanName(ctx, id, name); err != nil {
			s.log.Warn("take an installed mod out of the mod plan", "world", id, "error", err)
		}
	}
}

// UploadWarning warns, before the install, that the staged zip the plan
// uses was made for another game line than the world's, which the game
// refuses at start (SPEC 7.4, 9.5). It is zero otherwise.
func (p ModPlanPage) UploadWarning() i18n.Msg {
	made := world.OtherLine(p.Uploaded.FactorioVersion, p.World.GameVersion)
	if made == "" || !p.UsesUpload() {
		return i18n.Msg{}
	}
	return i18n.M("mods.upload.other_line", "mod", p.ident(p.Uploaded.Name), "version", p.Uploaded.Version, "made", made, "game", p.World.GameVersion)
}

// UsesUpload reports whether a change in the plan comes from the staged zip.
func (p ModPlanPage) UsesUpload() bool {
	return slices.ContainsFunc(p.Plan.Changes, func(c mods.Change) bool { return c.Upload })
}

// planSummary is what the audit log records: mod names and versions only.
func planSummary(p mods.Plan) string {
	var parts []string
	for _, c := range p.Changes {
		if c.Action == mods.ActKeep {
			continue
		}
		parts = append(parts, string(c.Action)+" "+strings.TrimSpace(c.Name+" "+c.To))
	}
	return clipSummary(strings.Join(parts, ", "))
}

const maxSummary = 500

// clipSummary cuts an audit summary at maxSummary bytes, never inside a
// character, and marks the cut.
func clipSummary(s string) string {
	if cut, ok := cutUTF8(s, maxSummary); ok {
		return cut + "…"
	}
	return s
}

// syncOffer is the link that matches a world's mods to its save, when the
// pre-start check found a mod of the save missing or turned off (SPEC 9.8,
// 17.9), or nil.
func syncOffer(check world.PreCheck, id string) *Offer {
	for _, pr := range check.Problems {
		if pr.Kind == world.ProblemModMissing || pr.Kind == world.ProblemModDisabled {
			return &Offer{Path: syncPath(id), Label: i18n.M("mods.sync.offer"), Plan: true}
		}
	}
	return nil
}

// UndoName is the label of the snapshot the failure's undo restores.
func (f *Failure) UndoName() i18n.Msg {
	if !f.UndoLabel.IsZero() {
		return f.UndoLabel
	}
	return i18n.M("worlds.snapshot.label.before_restore")
}
