package web

import (
	"context"
	"slices"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/world"
)

// HitClash is a search row's caution: why the mod may not run in the world,
// one paragraph per clash, each with its fix (SPEC 9.1).
type HitClash struct {
	Label i18n.Msg
	Texts []i18n.Msg
}

// clashWait bounds the portal lookups for the rows' cautions, so the rows
// arrive whole; a row that misses it shows none, and the plan panel still
// warns once the mod is picked (SPEC 9.1).
var clashWait = 2 * time.Second

// rowClashes words, for each named row the world has not installed, why the
// mod may not run beside the world's mods and the plan (SPEC 9.1, 9.2, 9.7).
func (s *server) rowClashes(ctx context.Context, sum world.Summary, plan PlanPanel, names []string) map[string]HitClash {
	installed, err := s.worlds.Mods(sum.ID)
	if err != nil {
		return nil
	}
	have := map[string]world.InstalledMod{}
	for _, m := range installed {
		have[m.Name] = m
	}
	var ask []string
	for _, n := range names {
		if _, ok := have[n]; !ok && !builtinName(n) && !slices.Contains(ask, n) {
			ask = append(ask, n)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, clashWait)
	defer cancel()
	w := mods.World{GameVersion: sum.GameVersion, SpaceAge: sum.SpaceAge, Mods: installed}
	line := mods.GameLine(sum.GameVersion)
	spaceAge := world.SpaceAgeMods(sum.GameVersion)
	out := map[string]HitClash{}
	for name, r := range s.portal.Mods(ctx, ask) {
		if r.Err != nil {
			continue
		}
		mod := modArg(name, r.Mod.Title)
		var texts []i18n.Msg
		for _, c := range mods.Clashes(w, plan.planned, name, mods.NewestDeps(r.Mod, line)) {
			dlc := slices.Contains(spaceAge, c.Other)
			switch {
			case c.Code == mods.ConflictSpaceAgeOff && c.Other == world.ModSpaceAge:
				texts = append(texts, i18n.M("mods.hit.clash.space_age_off", "mod", mod))
			case c.Code == mods.ConflictSpaceAgeOff:
				texts = append(texts, i18n.M("mods.hit.clash.dlc_off", "mod", mod, "dlc", modArg(c.Other, "")))
			case dlc:
				texts = append(texts, i18n.M("mods.hit.clash.dlc_on", "mod", mod, "dlc", modArg(c.Other, "")))
			case builtinName(c.Other):
				// The base game cannot be turned off, so there is no fix to offer.
			case have[c.Other].Enabled:
				texts = append(texts, i18n.M("mods.hit.clash.installed", "mod", mod, "other", modArg(c.Other, have[c.Other].Title)))
			default:
				texts = append(texts, i18n.M("mods.hit.clash.planned", "mod", mod, "other", modArg(c.Other, s.portalTitle(ctx, c.Other))))
			}
		}
		if len(texts) > 0 {
			out[name] = HitClash{Label: i18n.M("mods.hit.clash.label", "mod", mod), Texts: texts}
		}
	}
	return out
}

// plannedDeps maps each mod the plan installs to the dependencies of the
// release it installs; a pick the plan could not be worked out for has none.
func plannedDeps(picks []string, plan mods.Plan) map[string][]string {
	out := map[string][]string{}
	for _, n := range picks {
		out[n] = nil
	}
	for _, c := range plan.Changes {
		if c.Enabled && c.Release != nil {
			out[c.Name] = c.Release.Dependencies
		}
	}
	return out
}
