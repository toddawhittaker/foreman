package web

import (
	"net/http"

	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// ModNotice is the Server page's one line about mods players cannot get
// (SPEC 9.3). It is empty when there are none or the portal
// cannot be asked.
type ModNotice struct {
	World  world.Summary
	Errors int
	// Mod and Version name the mod when there is exactly one; Title is its
	// title from info.json, "" when it has none (SPEC 9.15).
	Mod, Version, Title string
	Fix                 Offer
}

func (ModNotice) templateName() string { return "server" }

// handleModNotice loads after the Server page, so the portal never slows
// its first paint.
func (s *server) handleModNotice(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	n := ModNotice{World: sum}
	flags, err := s.planner.Availability(r.Context(), sum.ID)
	if err != nil {
		s.portalTrouble("check the mods on the portal", sum.ID, err)
	}
	var gone []world.GoneMod
	titles := s.worlds.InstalledTitles(sum.ID)
	for _, f := range flags {
		if f.Severity != mods.SevError {
			continue
		}
		n.Errors++
		n.Mod, n.Version, n.Title = f.Name, f.Version, titles[f.Name]
		gone = append(gone, world.GoneMod{Name: f.Name, Version: f.Version, Update: f.Update, Title: titles[f.Name]})
	}
	if n.Errors > 0 {
		n.Fix = goneFix(sum.ID, gone)
		if s.refusalOffers(sum, n.Fix) {
			n.Fix = Offer{}
		}
	}
	s.fragment(w, r, n, "mods-notice")
}

// refusalOffers reports whether the Server page shows a refusal whose main
// fix is the offer, so the page never carries two buttons for one plan.
func (s *server) refusalOffers(sum world.Summary, fix Offer) bool {
	res, ok := s.runs.result(sum.ID)
	if !ok {
		return false
	}
	f := ServerPage{World: sum, HaveResult: true, Result: res}.Failure()
	return f != nil && f.Fix != nil && f.Fix.Path == fix.Path
}

// ActiveModsPath is the Mods tab of the world the Server page is about.
func (p ServerPage) ActiveModsPath() string { return p.ActivePath() + "/mods" }

// ModNoticePath loads the Server page's mods notice, or is "" when Foreman
// has no portal to ask.
func (p ServerPage) ModNoticePath() string {
	if !p.HasWorld || !p.ModsNotice {
		return ""
	}
	return modsPath(p.World.ID) + "/notice"
}
