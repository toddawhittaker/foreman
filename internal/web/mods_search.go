package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// ModSearchPage lists the portal's mods that match a search, beside the
// world's plan (SPEC 9.1, 9.2). The Mods tab shows the same results.
type ModSearchPage struct {
	World      world.Summary
	Query      string
	QueryError i18n.Msg
	Results    ModHits
	// Tab says the results go into the Mods tab, which keeps its address.
	Tab bool
	// Paged says a page control brought the person here, so focus goes to
	// the results.
	Paged bool
	// LinkMiss says why a pasted portal link found no mod.
	LinkMiss i18n.Msg
	// Installed names the mods the world has already.
	Installed   map[string]bool
	Unreachable bool
	NoAccount   bool
	// Plan is the world's unfinished plan; Return is this page, for the
	// forms that change it without script.
	Plan   PlanPanel
	Return string
	// clash is each row's caution, by mod name.
	clash map[string]HitClash
}

func (ModSearchPage) templateName() string { return "modsearch" }
func (ModSearchPage) navItem() string      { return PathWorlds }
func (p ModSearchPage) hasErrors() bool    { return len(p.Problems()) > 0 }

// Problems lists the search field's error.
func (p ModSearchPage) Problems() []Problem {
	return problems(Problem{"mod-search", p.QueryError})
}

func (p ModSearchPage) Path() string     { return modsPath(p.World.ID) + "/search" }
func (p ModSearchPage) ModsPath() string { return modsPath(p.World.ID) }
func (p ModSearchPage) Line() string     { return mods.GameLine(p.World.GameVersion) }
func (p ModSearchPage) AccountPath() string {
	return accountLink(p.Path() + "?" + url.Values{"q": {p.Query}}.Encode())
}

// Tabs mark the Mods tab as the section the search belongs to.
func (p ModSearchPage) Tabs() WorldTabs {
	t := worldTabs(p.World, "mods")
	t.Under = true
	return t
}

// Searched says a search ran, so the panel lists what it found.
func (p ModSearchPage) Searched() bool {
	return p.Query != "" && p.QueryError.IsZero() && !p.Unreachable
}

// ModID is modID for the template.
func (ModSearchPage) ModID(name, part string) string { return modID(name, part) }

// PagePath is a page of the results shown. The Mods tab's own requests say
// so, so their answers keep the tab's address; the tab shows results only
// with script.
func (p ModSearchPage) PagePath(page int) string {
	q := url.Values{"q": {p.Query}, "page": {strconv.Itoa(page)}}
	if p.Tab {
		q.Set("in", "tab")
	}
	return p.Path() + "?" + q.Encode()
}

// Pager is the page controls above or below the results.
func (p ModSearchPage) Pager(where string) ResultPager { return ResultPager{Search: p, Where: where} }

// ResultPager is one set of page controls; Where is "top" or "bottom".
type ResultPager struct {
	Search ModSearchPage
	Where  string
}

// HitAct is what one result offers: State is "installed", "in_plan",
// "needed" (by the mod NeededBy) or "add" (SPEC 9.1).
type HitAct struct {
	Name, State, NeededBy string
	// ID is the slot's, swapped when the plan changes; ControlID is the
	// button's or, without one, the badge's, so focus has a place to go.
	ID, ControlID string
	Path, Return  string
	// OOB marks a slot sent after a change, to swap in place.
	OOB bool
	// Clash says why the mod may not run here; "+" stays, since the
	// review page offers the fix (SPEC 9.1, 9.2).
	Clash   *HitClash
	ClashID string
}

// Act is a result's state and control.
func (p ModSearchPage) Act(name string) HitAct {
	a := HitAct{Name: name, ID: modID(name, "act"), ControlID: modID(name, "plan"), Path: p.Plan.ChangePath(), Return: p.Return}
	switch {
	case p.Installed[name]:
		a.State = "installed"
	case p.Plan.Picked(name):
		a.State = "in_plan"
	case p.Plan.NeededBy(name) != "":
		a.State, a.NeededBy = "needed", p.Plan.NeededBy(name)
	default:
		a.State = "add"
	}
	if c, ok := p.clash[name]; ok && a.State != "installed" {
		a.Clash, a.ClashID = &c, modID(name, "clash")
	}
	return a
}

// handleModSearch searches the portal's list for the world's game line. It
// needs no account (SPEC 9.11). With script the Mods tab and this page ask
// it for their results as the person types.
func (s *server) handleModSearch(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	q := r.URL.Query()
	p := ModSearchPage{World: sum, Query: strings.TrimSpace(q.Get("q")), Installed: s.installedNames(sum.ID),
		Paged: q.Has("page"), Tab: q.Get("in") == "tab"}
	p.Return = planReturn(sum.ID, r.URL.RequestURI())
	if p.Tab {
		p.Return = modsPath(sum.ID)
	}
	panel, err := s.planPanel(r.Context(), sum, p.Return)
	if err != nil {
		s.fail(w, r, "read the mod plan", err)
		return
	}
	p.Plan = panel
	if q.Get("full") == "1" {
		p.Plan.Error = planFull()
	}
	// A search left empty without script is refused. Other text under 2
	// characters asks the portal nothing, with or without script: the
	// results say what to type (SPEC 9.1).
	if p.Query == "" && !isHTMX(r) {
		p.QueryError = i18n.M("mods.search.missing")
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	if searchTooShort(p.Query) {
		p.Query = ""
		s.page(w, r, http.StatusOK, u.Username, p)
		return
	}
	if searchTooLong(p.Query) {
		p.QueryError = i18n.M("mods.search.long", "count", maxSearchQuery)
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	p.NoAccount = !s.downloadsOn(r.Context())
	hits, miss, err := s.findMods(r.Context(), mods.GameLine(sum.GameVersion), p.Query)
	if err != nil {
		s.portalTrouble("search the mod portal", sum.ID, err)
		p.Unreachable = true
		s.page(w, r, http.StatusBadGateway, u.Username, p)
		return
	}
	p.LinkMiss = miss
	p.Results = pageOfHits(hits, readPage(q.Get("page")))
	names := make([]string, len(p.Results.Rows))
	for i, h := range p.Results.Rows {
		names[i] = h.Name
	}
	p.clash = s.rowClashes(r.Context(), sum, p.Plan, names)
	s.page(w, r, http.StatusOK, u.Username, p)
}

// findMods answers a search. A pasted mod portal link finds that one mod by
// its exact name; a mod that is not there comes back as a message, not an
// error (SPEC 9.1). Any other text is an ordinary search.
func (s *server) findMods(ctx context.Context, line, query string) ([]modportal.Hit, i18n.Msg, error) {
	name, isLink := modportal.PortalLinkName(query)
	if !isLink {
		hits, err := s.portal.Search(ctx, line, query)
		return hits, i18n.Msg{}, err
	}
	hit, err := s.portal.Lookup(ctx, line, name)
	switch {
	case err == nil:
		return []modportal.Hit{hit}, i18n.Msg{}, nil
	case errors.Is(err, modportal.ErrNotOnPortal):
		return nil, i18n.M("mods.search.link_unknown", "name", name), nil
	case errors.Is(err, modportal.ErrNoRelease):
		return nil, i18n.M("mods.search.link_no_release", "name", name, "line", line), nil
	}
	return nil, i18n.Msg{}, err
}

// maxSearchQuery bounds a search, which is only a name or a few words.
const maxSearchQuery = 100

// searchTooLong says a search is too long to run. A pasted link may carry a
// sub-page and tracking query, so only the mod name in it counts; plain text
// counts whole.
func searchTooLong(query string) bool {
	if name, isLink := modportal.PortalLinkName(query); isLink {
		query = name
	}
	return len(query) > maxSearchQuery
}

// searchTooShort says a search is too short to send to the portal, for the
// page and the MCP tool alike (SPEC 9.1).
func searchTooShort(query string) bool { return utf8.RuneCountInString(query) < 2 }
