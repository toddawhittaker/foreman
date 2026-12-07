package mods

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Lookup returns a mod with all its releases from the portal.
type Lookup func(ctx context.Context, name string) (modportal.Mod, error)

// World is what the resolver needs to know about a world.
type World struct {
	GameVersion string // exact, such as "2.0.72"
	SpaceAge    bool
	Mods        []world.InstalledMod
}

// Kind is what a request asks for.
type Kind string

// Request kinds (SPEC 9.2 to 9.5, 9.8).
const (
	KindInstall Kind = "install"
	KindUpdate  Kind = "update" // Names, or every portal mod when empty
	KindSync    Kind = "sync"
	KindEnable  Kind = "enable"
	KindDisable Kind = "disable"
	KindRemove  Kind = "remove"
	KindUpload  Kind = "upload"
)

// SaveMod is one mod and version from a save's mod list.
type SaveMod struct {
	Name, Version string
}

// ChoiceKind is the admin's decision for an unresolved mod (SPEC 9.10).
type ChoiceKind string

// Choices for an unresolved mod.
const (
	ChoiceUpload  ChoiceKind = "upload"
	ChoiceNearest ChoiceKind = "nearest"
	ChoiceWithout ChoiceKind = "without"
)

// Choice is the admin's decision for one unresolved mod.
type Choice struct {
	Kind      ChoiceKind
	Upload    *world.ModInfo // the uploaded zip's info.json, for ChoiceUpload
	Confirmed bool           // required for ChoiceWithout
}

// Request is one mod change asked for.
type Request struct {
	Kind     Kind
	Names    []string          // install, update, enable, disable, remove
	Optional []string          // optional dependencies the admin ticked
	Declined []string          // recommended dependencies the admin unticked
	Kept     []string          // offered orphans the admin unticked (SPEC 9.4)
	Upload   *world.ModInfo    // the uploaded zip's info.json, for KindUpload
	SaveMods []SaveMod         // for KindSync
	Choices  map[string]Choice // for KindSync, by mod name
	// AlsoDisable and AlsoRemove are installed mods a conflict's fix turns
	// off in the same plan, whatever its kind (SPEC 9.2, 17.9).
	AlsoDisable, AlsoRemove []string
	// Versions holds asked mods of an install or update to the release the
	// admin chose, by name; the resolver checks each against the portal's
	// releases on the world's line (SPEC 9.2, 9.3).
	Versions map[string]string
}

// Action is what a plan does to one mod.
type Action string

// Actions.
const (
	ActInstall   Action = "install"
	ActUpgrade   Action = "upgrade"
	ActDowngrade Action = "downgrade"
	ActEnable    Action = "enable"
	ActDisable   Action = "disable"
	ActRemove    Action = "remove"
	ActKeep      Action = "keep"
)

// ReasonCode says why a mod is in the plan.
type ReasonCode string

// Reasons.
const (
	WhyAsked      ReasonCode = "asked"
	WhyRequiredBy ReasonCode = "required-by"
	WhyOptionalOf ReasonCode = "optional-of"
	// WhyRecommendedBy is a "+" dependency, on unless the admin unticks it.
	WhyRecommendedBy ReasonCode = "recommended-by"
	WhyFromSave      ReasonCode = "from-save"
	WhyNotInSave     ReasonCode = "not-in-save"
	// WhyOnlyNeededBy is an orphan: only the removed mod Of required it.
	WhyOnlyNeededBy ReasonCode = "only-needed-by"
)

// Reason is a code plus the mod it names, if any; the web layer words it.
type Reason struct {
	Code ReasonCode
	Of   string `json:",omitempty"`
}

// Warning codes on a change.
const (
	WarnOlderThanSave = "older-than-save" // nearest release is below the save's
)

// Change is one mod's change in a plan.
type Change struct {
	Name    string
	From    string // installed version, empty when not installed
	To      string // version after the change
	Action  Action
	Why     Reason
	Enabled bool               // enabled after the change
	Release *modportal.Release `json:",omitempty"` // to download, if any
	Upload  bool               // comes from the uploaded zip
	Warning string             `json:",omitempty"`
}

// ConflictCode names a kind of conflict.
type ConflictCode string

// Conflicts. Mod is the mod in trouble; Other is the second mod involved.
const (
	ConflictIncompatible ConflictCode = "incompatible"  // Mod has "! Other", both enabled
	ConflictSpaceAgeOff  ConflictCode = "space-age-off" // Mod needs Space Age mod Other
	ConflictNoRelease    ConflictCode = "no-release"    // no release of Mod fits Needs
	ConflictVersion      ConflictCode = "version"       // Mod's fixed Version fails Needs
	ConflictNotOnPortal  ConflictCode = "not-on-portal"
	ConflictRequiredBy   ConflictCode = "required-by"   // Other needs Mod, which is going
	ConflictBuiltIn      ConflictCode = "built-in"      // built-in mods are not changed
	ConflictLocal        ConflictCode = "local"         // folder mods are not replaced
	ConflictNotInstalled ConflictCode = "not-installed" // asked to change a missing mod
	ConflictBadDep       ConflictCode = "bad-dependency"
	ConflictTooComplex   ConflictCode = "too-complex"
	ConflictBadRequest   ConflictCode = "bad-request"

	// ConflictNoSuchRelease: the portal has no release Version of Mod on
	// the world's line, as for a version the admin chose.
	ConflictNoSuchRelease ConflictCode = "no-such-release"
)

// Need is one version constraint on a mod and the mod that set it.
type Need struct {
	By, Op, Version string
}

// Conflict is one reason a plan cannot be applied.
type Conflict struct {
	Code    ConflictCode
	Mod     string
	Other   string `json:",omitempty"`
	Version string `json:",omitempty"`
	Needs   []Need `json:",omitempty"`
	Text    string `json:",omitempty"` // a malformed dependency string
}

// Unresolved is a save's mod whose exact version the portal does not have.
type Unresolved struct {
	Name, Version string
	Nearest       string // nearest release on the world's line, or empty
	Choice        *Choice
}

// Offer is an optional dependency the admin may tick. Chosen is true once
// it is ticked: it stays offered, so the page keeps its box (SPEC 9.2).
// A recommended one starts ticked.
type Offer struct {
	Name, Of    string
	Chosen      bool
	Recommended bool
}

// Plan is the resolved change, shown before anything applies.
type Plan struct {
	Changes    []Change
	Conflicts  []Conflict
	Unresolved []Unresolved
	Optional   []Offer
	// Orphans are installed mods only the removed mods required, offered
	// for removal too; Chosen is true while ticked (SPEC 9.4).
	Orphans []Offer
	// Unavailable are recommended mods left out because the portal lacks
	// them or they would conflict; they never block the plan (SPEC 9.2).
	Unavailable []Offer
	// Releases lists, newest first, the portal's releases on the world's
	// line of each mod an install or update names, for its version list.
	// It is not the plan, so it is not hashed.
	Releases map[string][]string `json:"-"`
	// Requires lists, for each enabled mod that is not built in, the mods
	// its required dependencies name, so a page can show which mod needs
	// which (SPEC 9.2). It is derived from the plan, so it is not hashed.
	Requires map[string][]string `json:"-"`
}

// Applicable reports whether the plan may be applied: no conflict, and
// every unresolved mod has a usable choice.
func (p Plan) Applicable() bool {
	if len(p.Conflicts) > 0 {
		return false
	}
	for _, u := range p.Unresolved {
		if !usableChoice(u) {
			return false
		}
	}
	return true
}

func usableChoice(u Unresolved) bool {
	if u.Choice == nil {
		return false
	}
	switch u.Choice.Kind {
	case ChoiceUpload:
		return u.Choice.Upload != nil
	case ChoiceNearest:
		return u.Nearest != ""
	case ChoiceWithout:
		return u.Choice.Confirmed
	}
	return false
}

// plan writes the final round; left names the offered mods shown as
// unavailable: recommended mods left out, and offers that do not fit.
func (r *resolver) plan(unresolved []Unresolved, left map[string]bool) Plan {
	p := Plan{Orphans: r.orphans}
	names := make([]string, 0, len(r.targets))
	for n := range r.targets {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		t := r.targets[n]
		if t.builtin {
			continue
		}
		c := Change{Name: n, From: t.from, To: t.version, Why: t.why, Enabled: t.enabled,
			Release: t.release, Upload: t.upload != nil, Warning: t.warning}
		switch {
		case t.remove:
			c.Action, c.To = ActRemove, ""
		case !t.installed && (!t.enabled || t.version == ""):
			continue
		case !t.installed:
			c.Action = ActInstall
		case t.version != "" && world.CompareVersions(t.version, t.from) > 0:
			c.Action = ActUpgrade
		case t.version != "" && world.CompareVersions(t.version, t.from) < 0:
			c.Action = ActDowngrade
		case t.upload != nil:
			c.Action = ActUpgrade // same version, replaced by the uploaded zip
		case t.enabled && !t.fromEnabled:
			c.Action = ActEnable
		case !t.enabled && t.fromEnabled:
			c.Action = ActDisable
		case t.why == (Reason{}):
			continue
		default:
			c.Action, c.To = ActKeep, t.from
		}
		if c.To == "" && c.Action != ActRemove {
			c.To = t.from
		}
		p.Changes = append(p.Changes, c)
		if c.Action != ActKeep && c.Action != ActDisable && c.Action != ActRemove {
			for _, d := range r.offers[n] {
				if r.inPlan(d.Name) {
					continue
				}
				o := Offer{Name: d.Name, Of: n, Chosen: r.wants(d, t), Recommended: d.Kind == Recommended}
				if left[d.Name] {
					p.Unavailable = append(p.Unavailable, o)
				} else {
					p.Optional = append(p.Optional, o)
				}
			}
		}
	}
	for _, n := range names {
		t := r.targets[n]
		if !t.enabled || t.builtin {
			continue
		}
		for _, d := range t.deps {
			if !d.required() {
				continue
			}
			if p.Requires == nil {
				p.Requires = map[string][]string{}
			}
			p.Requires[n] = append(p.Requires[n], d.Name)
		}
	}
	p.Conflicts = dedupe(r.conflicts)
	p.Unresolved = unresolved
	slices.SortFunc(p.Unresolved, func(a, b Unresolved) int { return strings.Compare(a.Name, b.Name) })
	byName := func(a, b Offer) int { return strings.Compare(a.Name+"\x00"+a.Of, b.Name+"\x00"+b.Of) }
	slices.SortFunc(p.Optional, byName)
	slices.SortFunc(p.Unavailable, byName)
	p.Optional, p.Unavailable = onePerMod(p.Optional), onePerMod(p.Unavailable)
	return p
}

// onePerMod keeps one offer per mod, so a mod two parents offer gets one
// box (SPEC 9.2); it is chosen, or recommended, if any parent's offer is.
func onePerMod(os []Offer) []Offer {
	var out []Offer
	at := map[string]int{}
	for _, o := range os {
		if i, ok := at[o.Name]; ok {
			out[i].Chosen = out[i].Chosen || o.Chosen
			out[i].Recommended = out[i].Recommended || o.Recommended
			continue
		}
		at[o.Name] = len(out)
		out = append(out, o)
	}
	return out
}

func dedupe(cs []Conflict) []Conflict {
	key := func(c Conflict) string {
		b, _ := json.Marshal(c)
		return string(b)
	}
	slices.SortFunc(cs, func(a, b Conflict) int { return strings.Compare(key(a), key(b)) })
	return slices.CompactFunc(cs, func(a, b Conflict) bool { return key(a) == key(b) })
}

// HashPlan is a stable digest of a plan and the drops the admin is asked
// to confirm (SPEC 9.4), so the plan shown and the plan recomputed when it
// is applied can be compared, and a confirmation binds to the names it
// was given for. Ticking "continue without" does not change what will
// happen, so it does not change the digest.
func HashPlan(p Plan, drops []string) string {
	p.Unresolved = slices.Clone(p.Unresolved)
	for i, u := range p.Unresolved {
		if u.Choice != nil {
			c := *u.Choice
			c.Confirmed = false
			p.Unresolved[i].Choice = &c
		}
	}
	b, _ := json.Marshal(struct {
		Plan  Plan
		Drops []string
	}{p, drops})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// findRelease returns the release at version, on line when line is set.
func findRelease(mod *modportal.Mod, version, line string) *modportal.Release {
	if mod == nil {
		return nil
	}
	for _, rel := range mod.Releases {
		if rel.Version == version && (line == "" || rel.FactorioVersion == line) {
			return &rel
		}
	}
	return nil
}

// nearest is the lowest release on line above version, else the newest
// below it (SPEC 9.10).
func nearest(mod *modportal.Mod, version, line string) string {
	if mod == nil {
		return ""
	}
	above, below := "", ""
	for _, rel := range mod.Releases {
		if rel.FactorioVersion != line {
			continue
		}
		c := world.CompareVersions(rel.Version, version)
		if c > 0 && (above == "" || world.CompareVersions(rel.Version, above) < 0) {
			above = rel.Version
		}
		if c < 0 && (below == "" || world.CompareVersions(rel.Version, below) > 0) {
			below = rel.Version
		}
	}
	if above != "" {
		return above
	}
	return below
}
