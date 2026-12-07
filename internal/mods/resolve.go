package mods

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

// maxSteps bounds the greedy walk; real mod sets settle in far fewer.
const maxSteps = 10000

type target struct {
	from        string // installed version
	fromEnabled bool
	installed   bool
	version     string
	enabled     bool
	fixed       bool // version may not change
	builtin     bool
	local       bool
	off         bool // turned off by this request; never re-enabled
	remove      bool
	newest      bool // prefer the newest release over the installed one
	upload      *world.ModInfo
	release     *modportal.Release
	notOnPortal bool
	localDeps   []string // the installed version's own info.json dependencies
	deps        []Dep
	why         Reason
	warning     string
}

type resolver struct {
	ctx       context.Context
	lookup    Lookup
	line      string
	targets   map[string]*target
	needs     map[string]map[string]Dep // mod -> requirer -> dep
	offers    map[string][]Dep          // requirer -> optional dependencies
	chosen    map[string]bool
	declined  map[string]bool // recommended mods the admin unticked, or left out
	recommend bool            // recommended mods start ticked
	cache     map[string]*modportal.Mod
	conflicts []Conflict
	queue     []string
	orphans   []Offer
}

// Resolve turns a request into a plan, greedily and without backtracking
// (SPEC 9.2): for each required dependency it keeps the installed version
// if it meets every constraint, else takes the newest release on the
// world's game line that meets every constraint collected so far. It
// returns an error only when the portal fails in a way other than not
// having a mod.
//
// A recommended mod that cannot be had is left out and the change
// resolved again without it, so it never blocks the plan. Each round
// leaves out at least one more mod, so the rounds end.
func Resolve(ctx context.Context, w World, req Request, lookup Lookup) (Plan, error) {
	cache := map[string]*modportal.Mod{}
	declined := map[string]bool{}
	for _, n := range req.Declined {
		declined[n] = true
	}
	left := map[string]bool{}
	for {
		r, unresolved, err := resolveOnce(ctx, w, req, lookup, cache, declined)
		if err != nil {
			return Plan{}, err
		}
		out := r.unavailable()
		if len(out) == 0 {
			misfit, err := r.misfits()
			if err != nil {
				return Plan{}, err
			}
			for n := range left {
				misfit[n] = true
			}
			p := r.plan(unresolved, misfit)
			if req.Kind == KindInstall || req.Kind == KindUpdate {
				if p.Releases, err = r.releases(req.Names); err != nil {
					return Plan{}, err
				}
			}
			return p, nil
		}
		for _, n := range out {
			declined[n], left[n] = true, true
		}
	}
}

func resolveOnce(ctx context.Context, w World, req Request, lookup Lookup, cache map[string]*modportal.Mod, declined map[string]bool) (*resolver, []Unresolved, error) {
	r := &resolver{
		ctx: ctx, lookup: lookup, line: GameLine(w.GameVersion),
		targets: map[string]*target{}, needs: map[string]map[string]Dep{},
		offers: map[string][]Dep{}, chosen: map[string]bool{}, cache: cache,
		declined: declined, recommend: req.Kind != KindSync,
	}
	for _, n := range req.Optional {
		r.chosen[n] = true
	}
	r.addWorld(w)
	var unresolved []Unresolved
	var err error
	switch req.Kind {
	case KindInstall:
		r.install(req.Names)
		err = r.choose(req.Names, req.Versions)
	case KindUpdate:
		r.update(req.Names)
		err = r.choose(req.Names, req.Versions)
	case KindEnable:
		r.enable(req.Names)
	case KindDisable, KindRemove:
		r.turnOff(req.Names, req.Kind == KindRemove)
	case KindUpload:
		r.addUpload(req.Upload, Reason{Code: WhyAsked})
	case KindSync:
		unresolved, err = r.sync(req.SaveMods, req.Choices)
	default:
		r.conflict(Conflict{Code: ConflictBadRequest})
	}
	r.turnOff(req.AlsoDisable, false)
	r.turnOff(req.AlsoRemove, true)
	if err != nil {
		return nil, nil, err
	}
	if err := r.walk(); err != nil {
		return nil, nil, err
	}
	r.offerOrphans(req.Kept)
	r.check()
	return r, unresolved, nil
}

// wants reports whether an optional dependency is turned on: ticked, or
// recommended by a mod this plan changes and not unticked. A sync takes
// only the save's mods.
func (r *resolver) wants(d Dep, of *target) bool {
	return r.chosen[d.Name] || (d.Kind == Recommended && r.recommend && of.changes() && !r.declined[d.Name])
}

// changes reports whether the plan installs, re-versions, replaces or turns
// on this mod; an installed mod left as it is pulls in nothing new (SPEC 9.2).
func (t *target) changes() bool {
	return !t.installed || t.version != t.from || t.upload != nil || (t.enabled && !t.fromEnabled)
}

// unavailable names the recommended mods behind this round's conflicts:
// each conflict's mods, followed up the chain of what pulled them in.
func (r *resolver) unavailable() []string {
	var out []string
	for _, c := range r.conflicts {
		names := []string{c.Mod, c.Other}
		for _, n := range c.Needs {
			names = append(names, n.By)
		}
		for _, n := range names {
			if m := r.recommendedRoot(n); m != "" && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// recommendedRoot is the mod that only a recommendation brought into the
// plan and that, through required dependencies, brought in name.
func (r *resolver) recommendedRoot(name string) string {
	for range len(r.targets) {
		t := r.targets[name]
		switch {
		case t == nil || !t.enabled:
			return ""
		case t.why.Code == WhyRecommendedBy:
			if r.wasOn(name) || r.chosen[name] || r.declined[name] || r.requiredByEnabled(name) {
				return ""
			}
			return name
		case t.why.Code == WhyRequiredBy:
			name = t.why.Of
		default:
			return ""
		}
	}
	return ""
}

// requiredByEnabled reports whether an enabled mod needs name outright.
func (r *resolver) requiredByEnabled(name string) bool {
	return r.requiredBy(name, func(string) bool { return true })
}

// requiredBy reports whether an enabled mod for which by is true needs
// name outright.
func (r *resolver) requiredBy(name string, by func(string) bool) bool {
	for n, t := range r.targets {
		if n == name || !t.enabled {
			continue
		}
		for _, d := range t.deps {
			if d.Name == name && d.required() && by(n) {
				return true
			}
		}
	}
	return false
}

func (r *resolver) addWorld(w World) {
	for n, on := range builtins(w) {
		r.targets[n] = &target{
			installed: true, from: w.GameVersion, version: w.GameVersion, fixed: true,
			builtin: true, enabled: on, fromEnabled: on,
		}
	}
	for _, m := range w.Mods {
		if m.BuiltIn {
			continue
		}
		// With two zips of one mod the game loads the newest, so the plan
		// starts from that one.
		if t := r.targets[m.Name]; t != nil && (t.builtin || world.CompareVersions(m.Version, t.from) <= 0) {
			continue
		}
		r.targets[m.Name] = &target{
			installed: true, from: m.Version, fromEnabled: m.Enabled, version: m.Version,
			enabled: m.Enabled, local: m.Local, fixed: m.Local, localDeps: m.Dependencies,
		}
	}
}

func (r *resolver) conflict(c Conflict) { r.conflicts = append(r.conflicts, c) }

// sortedNames lists every mod the resolver knows, by name, so each pass
// over them runs in the same order.
func (r *resolver) sortedNames() []string { return slices.Sorted(maps.Keys(r.targets)) }

// mod looks a mod up once per resolve; nil means the portal lacks it.
func (r *resolver) mod(name string) (*modportal.Mod, error) {
	if m, ok := r.cache[name]; ok {
		return m, nil
	}
	m, err := r.lookup(r.ctx, name)
	if errors.Is(err, modportal.ErrNotOnPortal) {
		r.cache[name] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.cache[name] = &m
	return &m, nil
}

// check finds what the walk could not fix, over the final enabled set.
func (r *resolver) check() {
	names := r.sortedNames()
	for _, n := range names {
		t := r.targets[n]
		if !t.enabled {
			continue
		}
		needs := r.activeNeeds(n)
		switch {
		case t.builtin:
		case t.version == "" && t.notOnPortal:
			r.conflict(Conflict{Code: ConflictNotOnPortal, Mod: n})
			continue
		case t.version == "":
			r.conflict(Conflict{Code: ConflictNoRelease, Mod: n, Needs: needs})
			continue
		}
		for _, need := range needs {
			if !(Dep{Op: need.Op, Version: need.Version}).Allows(t.version) {
				r.conflict(Conflict{Code: ConflictVersion, Mod: n, Version: t.version, Needs: needs})
				break
			}
		}
		for _, d := range t.deps {
			dt := r.targets[d.Name]
			on := dt != nil && dt.enabled
			if c, ok := depConflict(n, d, on, dt != nil && dt.builtin && !on); ok {
				r.conflict(c)
			} else if d.required() && !on {
				r.conflict(Conflict{Code: ConflictRequiredBy, Mod: d.Name, Other: n})
			}
		}
	}
}

// activeNeeds lists the constraints on a mod from enabled mods, by requirer.
func (r *resolver) activeNeeds(name string) []Need {
	var out []Need
	for by, d := range r.needs[name] {
		if r.present(by) && d.Op != "" {
			out = append(out, Need{By: by, Op: d.Op, Version: d.Version})
		}
	}
	slices.SortFunc(out, func(a, b Need) int { return strings.Compare(a.By, b.By) })
	return out
}

// GameLine is a game version's major.minor line, as the portal names it:
// "2.0" for "2.0.72".
func GameLine(gameVersion string) string {
	parts := strings.SplitN(gameVersion, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "." + parts[1]
}
