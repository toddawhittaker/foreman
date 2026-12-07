package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The plan panel's routes: add or remove one picked mod, or clear them all
// (SPEC 9.2, 9.14).
const (
	PathModPlanMods  = "/worlds/{id}/mods/plan/mods"
	PathModPlanClear = "/worlds/{id}/mods/plan/clear"
	// PathModPlanGone opens the plan that updates the mods the portal no
	// longer offers (SPEC 9.3).
	PathModPlanGone = "/worlds/{id}/mods/plan/gone"
)

// maxPanelRows bounds the result rows one change redraws: a page shows ten.
const maxPanelRows = hitsPerPage

func (s *server) modPlanRoutes() {
	s.mux.HandleFunc("POST "+PathModPlanMods, s.requireUser(s.handlePlanMods))
	s.mux.HandleFunc("POST "+PathModPlanClear, s.requireUser(s.handlePlanClear))
}

// PlanPanel is a world's unfinished mod plan beside the search results. Only
// the picked names are saved; what they need is worked out each time it is
// drawn (SPEC 9.14).
type PlanPanel struct {
	World world.Summary
	// Picks are the mods picked with "+", oldest first; Started is when the
	// first was picked. Roots list them newest first.
	Picks   []string
	Started time.Time
	// Roots are the picks, newest first so the latest show at the top of a
	// capped card, each with the dependencies that change under it.
	Roots []PlanNode
	// Count is how many distinct mods the plan installs or changes.
	Count int
	// Unreachable says the portal could not be asked, so only the names show.
	Unreachable bool
	// Error says why a "+" was refused.
	Error i18n.Msg
	// Return is the page the panel's forms come back to without script.
	Return string
	// Said is announced after a change made with script, and Focus is the
	// id that takes focus then (WCAG 4.1.3, 2.4.3).
	Said  i18n.Msg
	Focus string
	// Step is step 2's main button when the panel is on the Mods tab of an
	// Unfinished world; the panel then has no Review of its own (SPEC 5.6).
	Step *FlowNext
	// neededBy maps a dependency in the tree to the title of the first mod
	// it shows under.
	neededBy map[string]string
	// planned maps each mod the plan installs to its dependencies, for the
	// search rows' cautions.
	planned map[string][]string
}

// FlowNext is step 2's main button in its footer (SPEC 5.6). Review says it
// opens the plan's review; OOB swaps it in after a change to the plan.
type FlowNext struct {
	Path   string
	Label  i18n.Msg
	Review bool
	OOB    bool
}

// stepTwoNext is step 2's main button: a plan with mods in it is reviewed
// and installed before step 3; without one it goes straight on, naming step
// 4 when step 3 has nothing to set (SPEC 5.6).
func stepTwoNext(id string, picks, count int, unreachable, noModSettings bool) FlowNext {
	switch {
	case picks > 0 && (unreachable || count == 0):
		return FlowNext{Path: kindPlanPath(id, mods.KindInstall, ""), Label: i18n.M("newmap.next.review_plain"), Review: true}
	case picks > 0:
		return FlowNext{Path: kindPlanPath(id, mods.KindInstall, ""), Label: i18n.M("newmap.next.review", "count", count), Review: true}
	case noModSettings:
		return FlowNext{Path: flowModSettingsPath(id), Label: i18n.M("newmap.next.map")}
	}
	return FlowNext{Path: flowModSettingsPath(id), Label: i18n.M("newmap.next.mod_settings")}
}

// onModsTab says a panel that returns to ret sits on the Mods tab, not the
// search page.
func onModsTab(id, ret string) bool { return !strings.HasPrefix(ret, modsPath(id)+"/search") }

// PlanNode is one mod in the panel's tree.
type PlanNode struct {
	Name, Title, Version string
	// NotOnPortal says the portal lacks the mod, so its name is not linked.
	NotOnPortal bool
	// Of names every mod that needs this one; zero for a pick (SPEC 9.2).
	Of i18n.Msg
	// parent is the title of the mod this one shows under.
	parent string
	// Note says what changes for a mod already installed.
	Note     i18n.Msg
	Warnings []PlanWarning
	Children []PlanNode
}

// PlanWarning is one problem with a mod in the plan. Key names it by its
// code and what it is about, never its place in the list, so the warning
// is known across a redraw (listmotion.js) when one before it goes.
type PlanWarning struct {
	Key string
	Msg i18n.Msg
}

// Linked says the mod's name links to its portal page.
func (n PlanNode) Linked() bool { return !n.NotOnPortal }

func (p PlanPanel) ModsPath() string   { return modsPath(p.World.ID) }
func (p PlanPanel) ChangePath() string { return worldURL(PathModPlanMods, p.World.ID) }
func (p PlanPanel) ClearPath() string  { return worldURL(PathModPlanClear, p.World.ID) }

// ReviewPath is today's plan page for the picks; it adds their dependencies.
func (p PlanPanel) ReviewPath() string { return kindPlanPath(p.World.ID, mods.KindInstall, "") }

// RemoveID is the id of a pick's cross in the panel.
func (PlanPanel) RemoveID(name string) string { return modID(name, "unpick") }

// Names are the picks' titles, for the phone bar's one line.
func (p PlanPanel) Names() string {
	out := make([]string, len(p.Roots))
	for i, n := range p.Roots {
		out[i] = n.Title
	}
	return strings.Join(out, ", ")
}

// Picked reports whether a mod was picked with "+".
func (p PlanPanel) Picked(name string) bool { return slices.Contains(p.Picks, name) }

// NeededBy is the title of the mod that needs name, when name is in the
// plan only as a dependency.
func (p PlanPanel) NeededBy(name string) string { return p.neededBy[name] }

// planPanel reads a world's picks and works out what they need now.
func (s *server) planPanel(ctx context.Context, sum world.Summary, ret string) (PlanPanel, error) {
	p, err := s.planPanelTree(ctx, sum, ret)
	if err == nil && onModsTab(sum.ID, ret) && sum.Unfinished && !s.ready(ctx, sum) {
		next := stepTwoNext(sum.ID, len(p.Picks), p.Count, p.Unreachable, s.noModSettings(sum.ID))
		p.Step = &next
	}
	return p, err
}

// planPanelTree is the panel's picks and their tree.
func (s *server) planPanelTree(ctx context.Context, sum world.Summary, ret string) (PlanPanel, error) {
	p := PlanPanel{World: sum, Return: ret}
	picked, err := s.store.ModPlan(ctx, sum.ID)
	if err != nil {
		return PlanPanel{}, err
	}
	if len(picked) == 0 {
		return p, nil
	}
	p.Started = picked[0].AddedAt
	for _, m := range picked {
		p.Picks = append(p.Picks, m.Name)
	}
	newest := slices.Clone(p.Picks)
	slices.Reverse(newest)
	plan, _, err := s.planner.Plan(ctx, sum.ID, mods.Request{Kind: mods.KindInstall, Names: p.Picks})
	p.planned = plannedDeps(p.Picks, plan)
	if err != nil {
		s.portalTrouble("work out the mod plan", sum.ID, err)
		p.Unreachable = true
		for _, n := range newest {
			p.Roots = append(p.Roots, PlanNode{Name: n, Title: n})
		}
		return p, nil
	}
	t := planTree{plan: plan, line: mods.GameLine(sum.GameVersion), titles: map[string]string{}, changes: map[string]mods.Change{},
		title: func(name string) string { return s.portalTitle(ctx, name) }}
	p.Roots, p.Count, p.neededBy = t.build(newest)
	return p, nil
}

// portalTitle is the portal's title for a mod, or its name when the portal
// has none. A built-in mod's portal title is a placeholder, so the portal is
// not asked; modArg names it.
func (s *server) portalTitle(ctx context.Context, name string) string {
	if builtinName(name) {
		return name
	}
	if m, err := s.portal.Mod(ctx, name); err == nil && m.Title != "" {
		return m.Title
	}
	return name
}

// planTree turns a resolved plan into the panel's tree: each pick with the
// dependencies that change under it, a shared one once, under the first mod
// that needs it, naming them all; built-in and already fitting mods left out (SPEC 9.2).
type planTree struct {
	plan    mods.Plan
	line    string
	title   func(string) string
	titles  map[string]string
	changes map[string]mods.Change
}

func (t *planTree) build(picks []string) ([]PlanNode, int, map[string]string) {
	for _, c := range t.plan.Changes {
		t.changes[c.Name] = c
	}
	counted := map[string]bool{}
	neededBy := map[string]string{}
	roots := make([]PlanNode, 0, len(picks))
	for _, name := range picks {
		root := t.node(name, "")
		if c, ok := t.changes[name]; ok && c.Action == mods.ActKeep {
			root.Note = i18n.M("mods.plan_panel.installed")
		}
		seen := map[string]bool{name: true}
		root.Children = t.children(name, root.Title, picks, seen)
		roots = append(roots, root)
		t.count(root, counted, neededBy)
	}
	parents := map[string][]string{}
	gatherParents(roots, parents)
	placed := map[string]bool{}
	for i := range roots {
		roots[i].Children = placeOnce(roots[i].Children, parents, placed)
	}
	return roots, len(counted), neededBy
}

// gatherParents records, for each dependency, the titles of the mods it
// shows under, in order.
func gatherParents(ns []PlanNode, parents map[string][]string) {
	for _, n := range ns {
		if n.parent != "" && !slices.Contains(parents[n.Name], n.parent) {
			parents[n.Name] = append(parents[n.Name], n.parent)
		}
		gatherParents(n.Children, parents)
	}
}

// placeOnce keeps each dependency's first row, naming every mod that needs
// it, and drops its later rows.
func placeOnce(ns []PlanNode, parents map[string][]string, placed map[string]bool) []PlanNode {
	var out []PlanNode
	for _, n := range ns {
		if placed[n.Name] {
			continue
		}
		placed[n.Name] = true
		n.Of = titleList(parents[n.Name])
		n.Children = placeOnce(n.Children, parents, placed)
		out = append(out, n)
	}
	return out
}

// titleList lists mod titles as "a, b and c".
func titleList(titles []string) i18n.Msg {
	if len(titles) == 0 {
		return i18n.Msg{}
	}
	items := make([]i18n.Msg, len(titles))
	for i, t := range titles {
		items[i] = i18n.M("server.list.names", "names", i18n.Ident(t))
	}
	return andNames(items)
}

// count adds the tree's changing mods to counted, and each dependency's
// first parent to neededBy.
func (t *planTree) count(n PlanNode, counted map[string]bool, neededBy map[string]string) {
	if t.changing(n.Name) {
		counted[n.Name] = true
	}
	if n.parent != "" && neededBy[n.Name] == "" {
		neededBy[n.Name] = n.parent
	}
	for _, c := range n.Children {
		t.count(c, counted, neededBy)
	}
}

// children are the dependencies of name to show under the mod titled of.
// A hidden dependency's own changing dependencies are lifted into its place.
// Picks show as roots of their own, never under another pick.
func (t *planTree) children(name, of string, picks []string, seen map[string]bool) []PlanNode {
	var out []PlanNode
	for _, d := range t.plan.Requires[name] {
		if seen[d] || slices.Contains(picks, d) {
			continue
		}
		seen[d] = true
		if !t.shown(d) {
			out = append(out, t.children(d, of, picks, seen)...)
			continue
		}
		n := t.node(d, of)
		n.Children = t.children(d, n.Title, picks, seen)
		out = append(out, n)
	}
	return out
}

func (t *planTree) changing(name string) bool {
	c, ok := t.changes[name]
	return ok && c.Action != mods.ActKeep
}

// shown says a dependency belongs in the panel: it changes, or it has a
// problem. Built-in mods and installed ones that fit are left out.
func (t *planTree) shown(name string) bool {
	return t.changing(name) || len(t.warnings(name)) > 0
}

func (t *planTree) node(name, of string) PlanNode {
	n := PlanNode{Name: name, Title: t.titleOf(name), parent: of, Warnings: t.warnings(name)}
	for _, c := range t.plan.Conflicts {
		if c.Code == mods.ConflictNotOnPortal && c.Mod == name {
			n.NotOnPortal = true
		}
	}
	c, ok := t.changes[name]
	if !ok {
		return n
	}
	n.Version = c.To
	switch c.Action {
	case mods.ActUpgrade:
		n.Version, n.Note = c.From, i18n.M("mods.plan_panel.update", "version", c.To)
	case mods.ActDowngrade:
		n.Version, n.Note = c.From, i18n.M("mods.plan_panel.change", "version", c.To)
	case mods.ActEnable:
		n.Note = i18n.M("mods.plan_panel.enable")
	}
	return n
}

func (t *planTree) titleOf(name string) string {
	if v, ok := t.titles[name]; ok {
		return v
	}
	v := t.title(name)
	t.titles[name] = v
	return v
}

// warnings word, shortly, each conflict that names the mod (SPEC 9.2); the
// review page shows them in full with their fixes.
func (t *planTree) warnings(name string) []PlanWarning {
	var out []PlanWarning
	said := map[string]bool{}
	for _, c := range t.plan.Conflicts {
		var m i18n.Msg
		key := string(c.Code) + "-" + c.Version
		switch {
		case c.Code == mods.ConflictIncompatible && c.Other == name:
			m, key = i18n.M("mods.plan_panel.warn.incompatible", "mod", modArg(c.Mod, t.titleOf(c.Mod))), key+"-"+c.Mod
		case c.Mod != name:
			continue
		case c.Code == mods.ConflictNotOnPortal:
			m = i18n.M("mods.plan_panel.warn.not_on_portal")
		case c.Code == mods.ConflictNoRelease:
			m = i18n.M("mods.plan_panel.warn.no_release", "line", t.line)
		case c.Code == mods.ConflictIncompatible:
			m, key = i18n.M("mods.plan_panel.warn.incompatible", "mod", modArg(c.Other, t.titleOf(c.Other))), key+"-"+c.Other
		case c.Code == mods.ConflictVersion:
			m = i18n.M("mods.plan_panel.warn.version", "version", c.Version)
		case c.Code == mods.ConflictSpaceAgeOff:
			m = i18n.M("mods.plan_panel.warn.space_age")
		default:
			m, key = i18n.M("mods.plan_panel.warn.other"), "other"
		}
		if !said[key] {
			said[key] = true
			out = append(out, PlanWarning{Key: key, Msg: m})
		}
	}
	return out
}

// PlanUpdate is the reply to a change made with script: the panel, and
// each result row on the page with its new state, swapped out of band.
type PlanUpdate struct {
	Search ModSearchPage
	Rows   []string
}

func (PlanUpdate) templateName() string { return "modsearch" }

// Acts are the rows' new states, each marked to swap out of band.
func (u PlanUpdate) Acts() []HitAct {
	out := make([]HitAct, len(u.Rows))
	for i, n := range u.Rows {
		out[i] = u.Search.Act(n)
		out[i].OOB = true
	}
	return out
}

// StepNext is step 2's main button, swapped in beside the panel, as a
// change to the plan changes where it goes (SPEC 5.6).
func (u PlanUpdate) StepNext() *FlowNext {
	if u.Search.Plan.Step == nil {
		return nil
	}
	n := *u.Search.Plan.Step
	n.OOB = true
	return &n
}

func (s *server) handlePlanMods(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	name, op := strings.TrimSpace(r.PostFormValue("name")), r.PostFormValue("op")
	if name == "" || len(name) > maxPickName || (op != "add" && op != "remove") {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
		return
	}
	// A name the portal could never give is refused before it is saved; it
	// would only come from a hand-made request.
	if op == "add" && !world.ValidModName(name) {
		s.badPlanName(w, r, u, sum)
		return
	}
	full := false
	var err error
	// The picks as the panel shows them, newest first, before the change:
	// focus goes to the one that takes a removed pick's place.
	var shown []string
	if op == "remove" {
		picked, perr := s.store.ModPlan(r.Context(), sum.ID)
		if perr != nil {
			s.fail(w, r, "read the mod plan", perr)
			return
		}
		for i := len(picked) - 1; i >= 0; i-- {
			shown = append(shown, picked[i].Name)
		}
	}
	if op == "add" {
		err = s.store.AddModPlanName(r.Context(), sum.ID, name, u.Username, s.now())
		if errors.Is(err, store.ErrModPlanFull) {
			full, err = true, nil
		}
	} else {
		err = s.store.RemoveModPlanName(r.Context(), sum.ID, name)
	}
	if err != nil {
		s.fail(w, r, "change the mod plan", err)
		return
	}
	s.planChanged(w, r, u, sum, planChange{name: name, op: op, full: full, fromPanel: r.PostFormValue("from") == "panel", shown: shown})
}

// badPlanName refuses a "+" whose name is not one a mod can have: without
// script an error page, with htmx the panel saying so.
func (s *server) badPlanName(w http.ResponseWriter, r *http.Request, u store.User, sum world.Summary) {
	msg := i18n.M("mods.plan_panel.bad_name")
	if !isHTMX(r) {
		s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest, Detail: msg})
		return
	}
	panel, err := s.planPanel(r.Context(), sum, planReturn(sum.ID, r.PostFormValue("return")))
	if err != nil {
		s.fail(w, r, "read the mod plan", err)
		return
	}
	panel.Error, panel.Said, panel.Focus = msg, msg, "plan-heading"
	s.fragmentStatus(w, r, http.StatusBadRequest, PlanUpdate{Search: ModSearchPage{World: sum, Plan: panel}}, "plan-update")
}

func (s *server) handlePlanClear(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	if err := s.store.ClearModPlan(r.Context(), sum.ID); err != nil {
		s.fail(w, r, "clear the mod plan", err)
		return
	}
	s.planChanged(w, r, u, sum, planChange{op: "clear", fromPanel: true})
}

type planChange struct {
	name, op        string
	full, fromPanel bool
	// shown is the panel's picks, newest first, before a removal.
	shown []string
}

// focusAfterRemove is the pick that took the removed one's place in the
// panel (the next one down), else the one above it, else "".
func focusAfterRemove(c planChange, now []PlanNode) string {
	at := slices.Index(c.shown, c.name)
	if at < 0 {
		return ""
	}
	has := func(n string) bool { return slices.ContainsFunc(now, func(p PlanNode) bool { return p.Name == n }) }
	for _, n := range c.shown[at+1:] {
		if has(n) {
			return n
		}
	}
	for i := at - 1; i >= 0; i-- {
		if has(c.shown[i]) {
			return c.shown[i]
		}
	}
	return ""
}

// planChanged answers a change: without script it goes back where the
// person was; with htmx it sends the panel and the page's result rows.
func (s *server) planChanged(w http.ResponseWriter, r *http.Request, u store.User, sum world.Summary, c planChange) {
	back := planReturn(sum.ID, r.PostFormValue("return"))
	if !isHTMX(r) {
		loc, _ := url.Parse(back)
		q := loc.Query()
		q.Del("full")
		if c.full {
			q.Set("full", "1")
		}
		loc.RawQuery, loc.Fragment = q.Encode(), ""
		// A row's button comes back to its row; the panel's controls and a
		// refused "+" come back to the panel (WCAG 2.4.3).
		anchor := "#" + modID(c.name, "hit")
		if c.fromPanel || c.full || c.op == "clear" {
			anchor = "#plan-panel"
		}
		http.Redirect(w, r, loc.String()+anchor, http.StatusSeeOther) //nolint:gosec // a local path under this world's mods pages
		return
	}
	panel, err := s.planPanel(r.Context(), sum, back)
	if err != nil {
		s.fail(w, r, "read the mod plan", err)
		return
	}
	up := PlanUpdate{Search: ModSearchPage{World: sum, Plan: panel, Installed: s.installedNames(sum.ID), Return: back}}
	for _, n := range r.PostForm["row"] {
		if len(up.Rows) < maxPanelRows && len(n) <= maxPickName && !slices.Contains(up.Rows, n) {
			up.Rows = append(up.Rows, n)
		}
	}
	up.Search.clash = s.rowClashes(r.Context(), sum, panel, up.Rows)
	count := len(panel.Picks)
	switch {
	case c.full:
		up.Search.Plan.Error = planFull()
		up.Search.Plan.Said = up.Search.Plan.Error
	case c.op == "add":
		up.Search.Plan.Said = i18n.M("mods.plan_panel.added", "mod", i18n.Ident(s.portalTitle(r.Context(), c.name)), "count", count)
	case c.op == "remove":
		up.Search.Plan.Said = i18n.M("mods.plan_panel.removed", "mod", i18n.Ident(s.portalTitle(r.Context(), c.name)), "count", count)
	default:
		up.Search.Plan.Said = i18n.M("mods.plan_panel.cleared")
	}
	switch {
	case c.full || c.op == "clear" || count == 0:
		up.Search.Plan.Focus = "plan-heading"
	case c.fromPanel:
		n := focusAfterRemove(c, panel.Roots)
		if n == "" {
			n = panel.Roots[0].Name
		}
		up.Search.Plan.Focus = panel.RemoveID(n)
	default:
		up.Search.Plan.Focus = modID(c.name, "plan")
	}
	s.fragment(w, r, up, "plan-update")
}

// planFull says a "+" was refused because the plan is at its limit.
func planFull() i18n.Msg { return i18n.M("mods.plan_panel.full", "limit", store.MaxModPlanNames) }

// planReturn is where a plan change without script goes back to: the page
// it came from when that is one of this world's mods pages, else the tab.
func planReturn(id, ret string) string {
	ret = returnPath(ret)
	tab := modsPath(id)
	if ret == tab || strings.HasPrefix(ret, tab+"?") || strings.HasPrefix(ret, tab+"/search") {
		return ret
	}
	return tab
}

// installedNames names the world's mods; a folder that cannot be read
// names none, so its results offer "+" and the plan page says more.
func (s *server) installedNames(id string) map[string]bool {
	out := map[string]bool{}
	if list, err := s.worlds.Mods(id); err == nil {
		for _, m := range list {
			out[m.Name] = true
		}
	}
	return out
}
