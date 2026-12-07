package web

import (
	"encoding/hex"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// maxPickName bounds one picked mod name, which the plan saves; the
// portal's names are far shorter.
const maxPickName = 100

// planForm is a mod change request as the plan page's form carries it, so
// the server can recompute the plan instead of storing one (SPEC 9.14).
type planForm struct {
	Kind     mods.Kind
	Names    []string
	Optional []string
	// Declined are recommended mods the admin unticked. A box cannot send
	// "unticked", so each recommended box sends its name as "offered" too.
	Declined []string
	// Shown are the offers in the order the page showed them, so a redraw
	// keeps that order and adds new offers at the end.
	Shown []string
	// Kept are offered orphans the admin unticked; each orphan box sends
	// its name as "orphan-offered" too, for the same reason (SPEC 9.4).
	Kept []string
	// Save is the save a sync reads; Staged is an uploaded zip waiting in
	// the staging area (SPEC 9.5, 9.10).
	Save, Staged string
	// Choices and Confirmed are the admin's answers for unresolved mods.
	Choices   map[string]mods.ChoiceKind
	Confirmed map[string]bool
	// Hash and Fingerprint are the plan and mods folder the page showed.
	Hash, Fingerprint string
	// DropsConfirmed is the box that accepts losing what dropped mods
	// built. The names are worked out again on the post, never read.
	DropsConfirmed bool
	// planNotes are the redraw's one-time notes; a kept draft drops them.
	planNotes
	// AlsoDisable and AlsoRemove are installed mods a conflict's fix turns
	// off in the same plan (SPEC 9.2, 17.9).
	AlsoDisable, AlsoRemove []string
	// Versions are the releases the admin chose for asked mods of an
	// install or update, by name; a mod without one gets the newest that
	// fits (SPEC 9.2, 9.3).
	Versions map[string]string
	// FavoriteVersion is the game version of the favorite the plan came
	// from, when this Foreman does not support it: the review pins no
	// versions and says so (SPEC 5.12). Only a draft holds it.
	FavoriteVersion string
	// Dropped are the mods taken out of the review with its remove cross;
	// they leave the saved picks with the installed ones (SPEC 9.14). Only
	// a draft holds them.
	Dropped []string
}

// planNotes name what a click just did, for the sentence the redraw
// announces. The link or the request carries them; the plan does not.
type planNotes struct {
	// Removed names the mod a click just took out of the plan.
	Removed string
	// Added names the offer a tick just put in the plan, for the same
	// sentence. It comes from the box htmx names as the trigger, never
	// from the form.
	Added string
	// Versioned names the mod whose version list a change just redrew the
	// plan for, so the sentence names the offers that came or went. It
	// comes from the list htmx names as the trigger (DESIGN 8.11).
	Versioned string
	// Fixed names the installed mod a conflict's fix just added to
	// AlsoDisable or AlsoRemove (SPEC 9.2, 17.9).
	Fixed string
}

const (
	choicePrefix       = "choice-"
	confirmPrefix      = "confirm-"
	alsoDisableField   = "also-disable"
	alsoRemoveField    = "also-remove"
	orphanField        = "orphan"
	orphanOfferedField = "orphan-offered"
	keptField          = "kept"
	shownField         = "shown"
	versionPrefix      = "version-"
	draftField         = "draft"
	// askQueryField carries the address's query in the button's post.
	askQueryField = "q"
)

var planKinds = []mods.Kind{mods.KindInstall, mods.KindUpdate, mods.KindSync, mods.KindEnable, mods.KindDisable, mods.KindRemove, mods.KindUpload}

// toasts: the review after Generate from a favorite, or after a save
// upload, says the world was made (SPEC 5.12, 5.5). A redraw keeps the
// toast already shown.
func (p ModPlanPage) toasts() []Toast {
	switch {
	case p.Redraw:
	case p.Generated:
		return []Toast{{Text: i18n.M("favorites.review.generated", "name", p.World.Name), Drop: []string{generatedQuery}}}
	case p.Imported:
		return []Toast{{Text: i18n.M("worlds.world.imported", "name", p.World.Name), Drop: []string{importedQuery}}}
	}
	return nil
}

// readPlanForm reads a request from a query or a posted form; ok is false
// for one no page offers.
func readPlanForm(v url.Values) (planForm, bool) {
	f := planForm{
		Kind: mods.Kind(v.Get("kind")), Names: v["name"], Optional: v["optional"], Shown: v[shownField],
		Save: v.Get("save"), Staged: v.Get("staged"), Hash: v.Get("hash"), Fingerprint: v.Get("fingerprint"),
		DropsConfirmed: v.Get(dropsField) == "1",
		Choices:        map[string]mods.ChoiceKind{}, Confirmed: map[string]bool{},
		AlsoDisable: v[alsoDisableField], AlsoRemove: v[alsoRemoveField],
		planNotes: planNotes{Removed: v.Get("removed"), Fixed: v.Get("fixed")},
	}
	// The de-duplication below is quadratic, so the raw lists are bounded first.
	if len(v["declined"])+len(v["offered"]) > store.MaxModPlanNames {
		return planForm{}, false
	}
	for _, n := range append(slices.Clone(v["declined"]), v["offered"]...) {
		if !slices.Contains(f.Optional, n) && !slices.Contains(f.Declined, n) {
			f.Declined = append(f.Declined, n)
		}
	}
	if len(v[keptField])+len(v[orphanOfferedField]) > store.MaxModPlanNames {
		return planForm{}, false
	}
	for _, n := range append(slices.Clone(v[keptField]), v[orphanOfferedField]...) {
		if !slices.Contains(v[orphanField], n) && !slices.Contains(f.Kept, n) {
			f.Kept = append(f.Kept, n)
		}
	}
	// Each name can cost a portal request, so a crafted list is bounded.
	if !slices.Contains(planKinds, f.Kind) || len(f.Names) > store.MaxModPlanNames || len(f.Optional) > store.MaxModPlanNames || len(f.Declined) > store.MaxModPlanNames || len(f.Shown) > store.MaxModPlanNames ||
		len(f.AlsoDisable)+len(f.AlsoRemove) > store.MaxModPlanNames {
		return planForm{}, false
	}
	// Only an asked mod of an install or update has a version list. The
	// resolver checks the version against the portal's releases; here it
	// need only look like one.
	if f.Kind == mods.KindInstall || f.Kind == mods.KindUpdate {
		f.Versions = map[string]string{}
		for _, n := range f.Names {
			ver := v.Get(versionPrefix + n)
			if ver == "" {
				continue
			}
			if _, ok := world.ParseGameVersion(ver); !ok {
				return planForm{}, false
			}
			f.Versions[n] = ver
		}
	}
	for k, vals := range v {
		switch {
		case strings.HasPrefix(k, choicePrefix):
			switch c := mods.ChoiceKind(vals[0]); c {
			case mods.ChoiceUpload, mods.ChoiceNearest, mods.ChoiceWithout:
				f.Choices[strings.TrimPrefix(k, choicePrefix)] = c
			}
		case strings.HasPrefix(k, confirmPrefix):
			f.Confirmed[strings.TrimPrefix(k, confirmPrefix)] = vals[0] == "1"
		}
	}
	return f, true
}

// ModPlanPage shows a mod change before it applies (SPEC 9.2, 17.5, 17.8).
type ModPlanPage struct {
	// UploadLimit is the mod upload limit in bytes, which an unresolved
	// mod's drop zone shows.
	UploadLimit uint64
	World       world.Summary
	// Ready says the world's set-up is done, so the review is the world's
	// own (SPEC 5.6).
	Ready bool
	Form  planForm
	Plan  mods.Plan
	// Hash is the plan's digest the form posts back; Fingerprint the mods
	// folder's.
	Hash, Fingerprint string
	// Uploaded is the uploaded zip's mod, for an upload's heading.
	Uploaded world.ModInfo
	Running  bool
	// RunSnapshot is when the snapshot of an open run of mod changes was
	// taken, on a stopped world: the change keeps it and takes no new one
	// (SPEC 9.4). Zero when the change takes a snapshot.
	RunSnapshot time.Time
	CountdownForm
	NoAccount bool
	// Changed says the plan is not the one the admin confirmed, so nothing
	// was applied (SPEC 17.8).
	Changed bool
	// Error says why there is no plan; Retry offers to try again.
	Error i18n.Msg
	Retry bool
	// Draft is the token of the draft that holds the page's answers;
	// DraftLost says the draft a link named was gone, so the page started
	// again from the saved picks.
	Draft     string
	DraftLost bool
	// AskFirst says the request may have been another site's, so no plan
	// was worked out and the page offers a button that posts for it;
	// AskQuery is the address's query the button posts, empty when it is
	// too long to have come from Foreman's own link (SPEC 14.7).
	AskFirst bool
	AskQuery string
	// ConfirmErrors are unticked "continue without" boxes, by mod name.
	ConfirmErrors map[string]i18n.Msg
	Busy          i18n.Msg
	// UploadError is a refused zip for the unresolved mod UploadFor.
	UploadError i18n.Msg
	UploadFor   string
	// Drops are the mods the plan turns off or removes that the loading save
	// uses: the game deletes what they built once it starts without them.
	// DropsError is the unticked box after a post.
	Drops      []string
	DropsError i18n.Msg
	// Redraw says a script asked for the plan after a change on the page:
	// the plan is announced and focus stays where it was (WCAG 4.1.3).
	Redraw bool
	// Arrived says a link or a post of another page brought the plan in
	// with htmx, which swaps <main> without loading a page, so focus goes
	// to the heading, as a screen reader would start at a new page
	// (WCAG 2.4.3).
	Arrived bool
	// Generated says the world was just made from a favorite, whose mods
	// this plan installs (SPEC 5.12).
	Generated bool
	// Imported says the world was just made from an uploaded save, whose
	// mods this plan matches (SPEC 5.5, 9.8).
	Imported bool
	// Have are the world's mods now, for the conflicts' fixes.
	Have []world.InstalledMod
	// facts are the titles and offered mods' details, by mod name.
	facts map[string]ModFacts
}

// PlanStep is one of the plan page's "This will:" steps; Flip keys its
// place for the redraw's motion (listmotion.js).
type PlanStep struct {
	Flip string
	Text i18n.Msg
}

// Will is the plan page's numbered steps, which the change_mods preview
// gives too, or none when the page shows none: a plan with a conflict or
// nothing to do (SPEC 9.2, 17.8, 21.8).
func (p ModPlanPage) Will() []PlanStep {
	if len(p.Plan.Conflicts) > 0 || p.Nothing() {
		return nil
	}
	var will []PlanStep
	if n := p.Downloads(); n > 0 {
		will = append(will, PlanStep{"step-download", i18n.M("mods.plan.step.download", "count", n)})
	}
	if p.Running {
		will = append(will, PlanStep{"step-stop", i18n.M("mods.plan.step.stop", "world", p.World.Name)})
	}
	if p.RunSnapshot.IsZero() {
		will = append(will, PlanStep{"step-snapshot", i18n.M("mods.plan.step.snapshot", "label", i18n.M("worlds.snapshot.label.before_mods"))})
	} else {
		will = append(will, PlanStep{"step-snapshot", i18n.M("mods.plan.step.snapshot_kept", "time", momentUTC(p.RunSnapshot))})
	}
	change := i18n.M("mods.plan.step.change_stopped", "world", p.World.Name)
	if p.Running {
		change = i18n.M("mods.plan.step.change_start", "world", p.World.Name)
	}
	return append(will, PlanStep{"step-change", change})
}

// FromPicks says the plan installs mods the admin picked on the Mods tab,
// so it lists them with a way to take one out (SPEC 9.2).
func (p ModPlanPage) FromPicks() bool { return p.Form.Kind == mods.KindInstall && p.Form.Staged == "" }

// RemovePath takes name out of the draft's plan.
func (p ModPlanPage) RemovePath(name string) string {
	return draftPath(p.World.ID, p.Draft, "removed", name)
}

// DraftPath is the page drawn from its draft, for the address bar and to
// try again.
func (p ModPlanPage) DraftPath() string { return draftPath(p.World.ID, p.Draft) }

// RetryPath is where Try again goes.
func (p ModPlanPage) RetryPath() string { return p.DraftPath() }

// HeadFocus says the heading takes focus: the page was brought in by
// another page's link and no message of it takes focus first.
func (p ModPlanPage) HeadFocus() bool {
	return p.Arrived && !p.Redraw && !p.Changed && !p.hasErrors()
}

// AskPath is where the button of a page that asked first posts.
func (p ModPlanPage) AskPath() string { return worldURL(PathModPlanOpen, p.World.ID) }

// maxAddress is the longest address Foreman builds (SPEC 17).
const maxAddress = 512

// RedrawPath takes the form's answers and draws the plan again.
func (p ModPlanPage) RedrawPath() string { return worldURL(PathModPlanRedraw, p.World.ID) }

// Danger says the plan destroys something, so its box and button are the
// danger style: it removes a mod, drops what the save built, or goes on
// without a save's mod. Anything else is the primary action, on a running
// world too, whose restart the steps say in words (DESIGN 7.1, 8.11).
func (p ModPlanPage) Danger() bool {
	if len(p.Drops) > 0 || slices.ContainsFunc(p.Plan.Changes, func(c mods.Change) bool { return c.Action == mods.ActRemove }) {
		return true
	}
	return slices.ContainsFunc(p.Plan.Unresolved, func(u mods.Unresolved) bool {
		return u.Choice != nil && u.Choice.Kind == mods.ChoiceWithout
	})
}

// dropsMissing is the error for an unticked drops box: it names the one
// mod, or counts several.
func dropsMissing(drops []string) i18n.Msg {
	if len(drops) == 1 {
		return i18n.M("mods.drops.confirm_missing_one", "mod", i18n.Ident(drops[0]))
	}
	return i18n.M("mods.drops.confirm_missing", "count", len(drops))
}

// dropsField is the box that confirms the Drops.
const dropsField = "confirm-drops"

func (ModPlanPage) templateName() string { return "modplan" }
func (ModPlanPage) navItem() string      { return PathWorlds }
func (p ModPlanPage) hasErrors() bool {
	return len(p.Problems()) > 0 || !p.Error.IsZero() || len(p.Plan.Conflicts) > 0
}

// Problems lists the form's field errors in page order.
func (p ModPlanPage) Problems() []Problem {
	var out []Problem
	for _, u := range p.Plan.Unresolved {
		if msg, ok := p.ConfirmErrors[u.Name]; ok {
			out = append(out, Problem{modID(u.Name, "confirm"), msg})
		}
		if u.Name == p.UploadFor && !p.UploadError.IsZero() {
			out = append(out, Problem{modID(u.Name, "zip"), p.UploadError})
		}
	}
	return append(out, problems(Problem{dropsField, p.DropsError}, Problem{"countdown", p.CountdownError})...)
}

// modID is the id of a part of a mod's controls, made from the mod's name,
// so focus stays on the same mod when the plan is redrawn. Bytes an id
// cannot hold plainly are written as ".xx", which no name has, so two names
// never share an id.
func modID(name, part string) string {
	var b strings.Builder
	b.WriteString("mod-")
	for _, c := range []byte(name) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		default:
			b.WriteString("." + hex.EncodeToString([]byte{c}))
		}
	}
	return b.String() + "-" + part
}

// ModID is modID for the template.
func (ModPlanPage) ModID(name, part string) string { return modID(name, part) }

// UploadAction is where an unresolved mod's zip is posted: its draft holds
// the page's answers, so the plan that comes back keeps them.
func (p ModPlanPage) UploadAction(name string) string {
	q := url.Values{draftField: {p.Draft}, "for": {name}}
	if p.Countdown != "" {
		q.Set("countdown", p.Countdown)
	}
	return p.UploadPath() + "?" + q.Encode()
}

// UploadZone is an unresolved mod's zip field. It sits outside the plan's
// form, which cannot hold a second form, and posts as the mod's own form
// (DESIGN 7.10).
func (p ModPlanPage) UploadZone(name string, version string) DropZone {
	z := DropZone{ID: modID(name, "zip"), Name: modUploadField, Accept: ".zip", MaxBytes: p.UploadLimit,
		Label: i18n.M("mods.unresolved.upload_label", "mod", i18n.Ident(name), "version", version),
		Form:  modID(name, "zip") + "-form"}
	if p.UploadFor == name {
		z.Error = p.UploadError
	}
	return z
}

// FavoriteNote says the review's favorite was saved on a game version this
// Foreman does not support, so each mod gets the newest release that fits
// (SPEC 5.12); zero otherwise.
func (p ModPlanPage) FavoriteNote() i18n.Msg {
	if p.Form.FavoriteVersion == "" {
		return i18n.Msg{}
	}
	return i18n.M("favorites.review.unsupported_note", "version", p.Form.FavoriteVersion, "line", p.Line())
}

// ModDrops are the Drops the plan itself turns off or removes.
func (p ModPlanPage) ModDrops() []string {
	return slices.DeleteFunc(slices.Clone(p.Drops), p.spaceAgeMod)
}

// SpaceAgeDrops are the Drops that are Space Age content the save uses on a
// world with Space Age off, which the next start drops (SPEC 7.4).
func (p ModPlanPage) SpaceAgeDrops() []string {
	return slices.DeleteFunc(slices.Clone(p.Drops), func(n string) bool { return !p.spaceAgeMod(n) })
}

func (p ModPlanPage) spaceAgeMod(name string) bool {
	return slices.Contains(world.SpaceAgeMods(p.World.GameVersion), name)
}

// AsksRequired reports whether the form has a box or a field that must be
// filled, so it explains the required mark (DESIGN 7.2).
func (p ModPlanPage) AsksRequired() bool {
	if len(p.Drops) > 0 {
		return true
	}
	for _, u := range p.Plan.Unresolved {
		switch p.Choice(u.Name) {
		case string(mods.ChoiceWithout):
			return true
		case string(mods.ChoiceUpload):
			if p.Form.Staged == "" {
				return true
			}
		}
	}
	return false
}

// Announce is the sentence a screen reader hears after a redraw. After a
// conflict fix focus moves to the conflicts or the changes, which the
// reader then reads out, so that sentence stays short.
func (p ModPlanPage) Announce() i18n.Msg {
	switch {
	case !p.Error.IsZero():
		return p.Error
	case p.Form.Fixed != "" && len(p.Plan.Conflicts) > 0:
		return i18n.M("mods.plan.fixed_conflicts", "count", len(p.Plan.Conflicts))
	case len(p.Plan.Conflicts) > 0:
		return i18n.M("mods.plan.redrawn_conflicts", "count", len(p.Plan.Conflicts))
	case p.Nothing() && len(p.Versions()) > 0:
		return i18n.M("mods.version.same")
	case p.Nothing():
		return i18n.M("mods.plan.nothing")
	case p.Form.Fixed != "":
		return i18n.M("mods.plan.fixed", "count", p.Count())
	case p.Form.Removed != "":
		return i18n.M("mods.plan.removed", "mod", p.Form.Removed, "count", p.Count())
	case p.Form.Added != "":
		return i18n.M("mods.plan.added", "mod", p.Form.Added, "count", p.Count())
	case p.Form.Versioned != "":
		return p.versionAnnounce()
	}
	return i18n.M("mods.plan.redrawn", "count", p.Count())
}

// versionAnnounce is the sentence after a release is chosen: the release,
// the offers it brought in (a recommended one arrives ticked, so the
// install grows) and those it took out, then the count (DESIGN 8.11).
func (p ModPlanPage) versionAnnounce() i18n.Msg {
	var parts []i18n.Msg
	n := p.Form.Versioned
	ver := p.Form.Versions[n]
	if i := slices.IndexFunc(p.Plan.Changes, func(c mods.Change) bool { return c.Name == n }); i >= 0 && p.Plan.Changes[i].To != "" {
		ver = p.Plan.Changes[i].To
	}
	if ver != "" {
		parts = append(parts, i18n.M("mods.plan.version_chosen", "version", ver, "mod", p.ident(n)))
	}
	var in, out []i18n.Msg
	offered := map[string]bool{}
	for _, o := range p.Plan.Optional {
		offered[o.Name] = true
		if slices.Contains(p.Form.Shown, o.Name) {
			continue
		}
		item := i18n.M("server.list.names", "names", p.ident(o.Name))
		switch {
		case o.Recommended && o.Chosen:
			item = i18n.M("mods.plan.offer.recommended_ticked", "mod", p.ident(o.Name))
		case o.Recommended:
			item = i18n.M("mods.plan.offer.recommended", "mod", p.ident(o.Name))
		case o.Chosen:
			item = i18n.M("mods.plan.offer.ticked", "mod", p.ident(o.Name))
		}
		in = append(in, item)
	}
	for _, s := range p.Form.Shown {
		if !offered[s] {
			out = append(out, i18n.M("server.list.names", "names", p.ident(s)))
		}
	}
	if len(in) > 0 {
		parts = append(parts, i18n.M("mods.plan.offers_in", "mods", andNames(in)))
	}
	if len(out) > 0 {
		parts = append(parts, i18n.M("mods.plan.offers_out", "mods", andNames(out)))
	}
	parts = append(parts, i18n.M("mods.plan.redrawn", "count", p.Count()))
	return join(parts[0], parts[1:]...)
}

func (p ModPlanPage) Path() string       { return worldURL(PathModPlan, p.World.ID) }
func (p ModPlanPage) ModsPath() string   { return modsPath(p.World.ID) }
func (p ModPlanPage) UploadPath() string { return worldURL(PathModUpload, p.World.ID) }
func (p ModPlanPage) SavesPath() string  { return savesPath(p.World.ID) }
func (p ModPlanPage) Line() string       { return mods.GameLine(p.World.GameVersion) }

// AccountPath returns here after the account is entered. An upload cannot
// be posted again from a link, so it returns to the Mods tab.
func (p ModPlanPage) AccountPath() string {
	if p.Form.Staged != "" {
		return accountLink(p.ModsPath())
	}
	return accountLink(p.DraftPath())
}

// Tabs mark the Mods tab as the section the plan belongs to.
func (p ModPlanPage) Tabs() WorldTabs {
	t := worldTabs(p.World, "mods")
	t.Under = true
	return t
}

// InFlow says the review is step 2 of the guided Generate: the world is
// Unfinished and not yet Ready (SPEC 5.6).
func (p ModPlanPage) InFlow() bool { return inFlow(p.World, p.Ready) }

// Steps is the step bar with step 2 current. The plan is about to change
// the mods, so step 3 stays a link, which passes on when it has nothing.
func (p ModPlanPage) Steps() []FlowStep { return flowSteps(p.World.ID, flowStepMods, false) }

// NextPath is step 3, the mod settings.
func (p ModPlanPage) NextPath() string { return flowModSettingsPath(p.World.ID) }

// StepFoot says the review is step 2's plan of mods to install, so it ends
// with the step's footer, whose Next installs the plan (SPEC 5.6). A change
// to one installed mod stays a change on the Mods tab.
func (p ModPlanPage) StepFoot() bool { return p.InFlow() && p.Form.Kind == mods.KindInstall }

// Back is the footer's way back to the Mods tab.
func (p ModPlanPage) Back() FlowLink {
	return FlowLink{Path: modsPath(p.World.ID), Label: flowBackLabel(flowStepMods)}
}

// NextLabel names step 3 always: whether it has anything to set depends on
// the mods this install brings, so it is known only once they are in, and
// step 3 passes itself on when it has nothing (SPEC 5.6). It is the way on
// when there is nothing to install.
func (ModPlanPage) NextLabel() i18n.Msg { return i18n.M("newmap.next.mod_settings") }

// StepButton is the footer's install button in step 2: it says what the
// plan does, in the words the review's own button uses, and that step 3
// comes next, where it lands (SPEC 5.6, DESIGN 2). A plan that does more
// than install, such as a removal or a version change, says Change.
func (p ModPlanPage) StepButton() i18n.Msg {
	n := p.Count()
	if n == 0 {
		return p.NextLabel()
	}
	if !p.installLabel() || !p.onlyInstalls() {
		return i18n.M("mods.plan.button.change_next", "count", n)
	}
	if rec := p.ButtonRecommended(); !rec.IsZero() {
		return i18n.M("mods.plan.button.install_next_recommended", "count", n-p.recommendedCount(), "recommended", rec)
	}
	return i18n.M("mods.plan.button.install_next", "count", n)
}

// onlyInstalls says every change the plan makes is a new mod.
func (p ModPlanPage) onlyInstalls() bool {
	return !slices.ContainsFunc(p.Plan.Changes, func(c mods.Change) bool {
		return c.Action != mods.ActKeep && c.Action != mods.ActInstall
	})
}

// StepButtonRoom is StepButton's longest words while the plan offers mods
// to tick, with the recommended words when an offer is recommended, as
// ButtonRoom does, so ticking one never moves the links before it
// (DESIGN 6).
func (p ModPlanPage) StepButtonRoom() []i18n.Msg {
	if len(p.Plan.Optional) == 0 || p.Count() == 0 {
		return nil
	}
	const wide = 88
	main := p.StepButton()
	if main.Key == "mods.plan.button.install_next_recommended" {
		main = i18n.M("mods.plan.button.install_next", "count", wide)
	}
	room := []i18n.Msg{roomCount(main, wide)}
	if main.Key == "mods.plan.button.install_next" && slices.ContainsFunc(p.Plan.Optional, func(o mods.Offer) bool { return o.Recommended }) {
		room = append(room, i18n.M("mods.plan.button.recommended", "count", wide))
	}
	return room
}

// Heading is the page's question, naming the world (DESIGN 7.4).
func (p ModPlanPage) Heading() i18n.Msg {
	w := p.World.Name
	var one any = ""
	if len(p.Form.Names) == 1 {
		one = p.ident(p.Form.Names[0])
	}
	if p.extraKinds() {
		return i18n.M("mods.plan.heading.change", "world", w)
	}
	switch p.Form.Kind {
	case mods.KindInstall:
		if len(p.Form.Names) == 1 {
			return i18n.M("mods.plan.heading.install", "mod", one, "world", w)
		}
		if len(p.Form.Names) > 1 {
			return i18n.M("mods.plan.heading.install_some", "world", w)
		}
	case mods.KindUpdate:
		switch {
		case len(p.Form.Versions) > 0 && len(p.Form.Names) == 1:
			return i18n.M("mods.plan.heading.version", "mod", one, "world", w)
		case len(p.Form.Versions) > 0:
			return i18n.M("mods.plan.heading.change", "world", w)
		case len(p.Form.Names) == 1:
			return i18n.M("mods.plan.heading.update_one", "mod", one, "world", w)
		}
		return i18n.M("mods.plan.heading.update", "world", w)
	case mods.KindSync:
		return i18n.M("mods.plan.heading.sync", "world", w, "save", p.Form.Save)
	case mods.KindEnable:
		return i18n.M("mods.plan.heading.enable", "mod", one, "world", w)
	case mods.KindDisable:
		return i18n.M("mods.plan.heading.disable", "mod", one, "world", w)
	case mods.KindRemove:
		return i18n.M("mods.plan.heading.remove", "mod", one, "world", w)
	case mods.KindUpload:
		return i18n.M("mods.plan.heading.upload", "mod", p.ident(p.Uploaded.Name), "version", p.Uploaded.Version, "world", w)
	}
	return i18n.M("mods.plan.heading.change", "world", w)
}

// Count is how many mods the plan changes.
func (p ModPlanPage) Count() int {
	n := 0
	for _, c := range p.Plan.Changes {
		if c.Action != mods.ActKeep {
			n++
		}
	}
	return n
}

// Downloads is how many mods the plan downloads.
func (p ModPlanPage) Downloads() int {
	n := 0
	for _, c := range p.Plan.Changes {
		if c.Release != nil {
			n++
		}
	}
	return n
}

// Button is the confirming button's words, repeating the verb (DESIGN 7.4).
func (p ModPlanPage) Button() i18n.Msg {
	n := p.Count()
	// A chosen version may go back, so an update with one says "Change".
	if p.extraKinds() || p.Form.Kind == mods.KindUpdate && len(p.Form.Versions) > 0 {
		return i18n.M("mods.plan.button.change", "count", n)
	}
	switch p.Form.Kind {
	case mods.KindUpdate:
		return i18n.M("mods.plan.button.update", "count", n)
	case mods.KindSync:
		return i18n.M("mods.plan.button.sync", "count", n)
	case mods.KindEnable:
		return i18n.M("mods.plan.button.enable", "count", n)
	case mods.KindDisable:
		return i18n.M("mods.plan.button.disable", "count", n)
	case mods.KindRemove:
		return i18n.M("mods.plan.button.remove", "count", n)
	}
	return i18n.M("mods.plan.button.install", "count", n-p.recommendedCount())
}

// ButtonRecommended is the words after the install button's label that
// count the ticked recommended mods (SPEC 9.14); empty when none is ticked.
func (p ModPlanPage) ButtonRecommended() i18n.Msg {
	if n := p.recommendedCount(); n > 0 && p.installLabel() {
		return i18n.M("mods.plan.button.recommended", "count", n)
	}
	return i18n.Msg{}
}

// ButtonRoom is the confirming button's longest words while the plan
// offers mods to tick: its label at a two-digit count, the plural form most
// languages write longest, then the recommended words when an offer is
// recommended. The button keeps that box, so ticking an offer never widens
// it and moves Cancel beside it (DESIGN 6, "Controls stay put"). Empty when
// nothing is offered, as then the label cannot change.
func (p ModPlanPage) ButtonRoom() []i18n.Msg {
	if len(p.Plan.Optional) == 0 {
		return nil
	}
	const wide = 88
	room := []i18n.Msg{roomCount(p.Button(), wide)}
	if p.installLabel() && slices.ContainsFunc(p.Plan.Optional, func(o mods.Offer) bool { return o.Recommended }) {
		room = append(room, i18n.M("mods.plan.button.recommended", "count", wide))
	}
	return room
}

// roomCount is m with its count set to n.
func roomCount(m i18n.Msg, n int) i18n.Msg {
	args := maps.Clone(m.Args)
	if _, ok := args["count"]; ok {
		args["count"] = n
	}
	return i18n.Msg{Key: m.Key, Args: args}
}

// installLabel says the button is the plain "Install" one.
func (p ModPlanPage) installLabel() bool {
	if p.extraKinds() || p.Form.Kind == mods.KindUpdate && len(p.Form.Versions) > 0 {
		return false
	}
	switch p.Form.Kind {
	case mods.KindUpdate, mods.KindSync, mods.KindEnable, mods.KindDisable, mods.KindRemove:
		return false
	}
	return true
}

// recommendedCount is how many recommended mods the plan changes: the
// ones left ticked.
func (p ModPlanPage) recommendedCount() int {
	if !p.installLabel() {
		return 0
	}
	n := 0
	for _, c := range p.Plan.Changes {
		if c.Action != mods.ActKeep && c.Why.Code == mods.WhyRecommendedBy {
			n++
		}
	}
	return n
}

// Nothing says the plan changes no mod and asks nothing.
func (p ModPlanPage) Nothing() bool {
	return p.Error.IsZero() && p.Count() == 0 && len(p.Plan.Conflicts) == 0 && len(p.Plan.Unresolved) == 0
}

// CanApply says the confirming button is shown: every check the apply runs
// has passed, apart from an unticked "continue without" box, which is a
// field error after the post (DESIGN 7.1, 7.2, SPEC 17.8).
func (p ModPlanPage) CanApply() bool {
	if !p.Error.IsZero() || !p.Busy.IsZero() || len(p.Plan.Conflicts) > 0 || p.Count() == 0 && len(p.Plan.Unresolved) == 0 {
		return false
	}
	if p.NoAccount && p.Downloads() > 0 {
		return false
	}
	for _, u := range p.Plan.Unresolved {
		c := u.Choice
		if c == nil || c.Kind == mods.ChoiceUpload && c.Upload == nil || c.Kind == mods.ChoiceNearest && u.Nearest == "" {
			return false
		}
	}
	return true
}

// changeText words c after the mod's name, which its row shows as a
// title; a mod named in the reason shows by title too (SPEC 9.15).
func (p ModPlanPage) changeText(c mods.Change) i18n.Msg {
	var what i18n.Msg
	switch {
	case c.Action == mods.ActRemove:
		what = i18n.M("mods.plan.row.version", "version", c.From)
	case c.From != "" && c.From != c.To:
		what = i18n.M("mods.plan.row.from_to", "from", c.From, "to", c.To)
	case c.Upload:
		what = i18n.M("mods.plan.row.uploaded", "version", c.To)
	default:
		what = i18n.M("mods.plan.row.version", "version", c.To)
	}
	var why i18n.Msg
	switch c.Why.Code {
	case mods.WhyRequiredBy:
		needers := p.neededBy(c)
		why = i18n.M("mods.plan.why.required_by", "mod", needers[0])
		if len(needers) > 1 {
			why = i18n.M("mods.plan.why.required_by_several", "mods", andNames(needers))
		}
	case mods.WhyOptionalOf:
		why = i18n.M("mods.plan.why.optional_of", "mod", p.ident(c.Why.Of))
	case mods.WhyRecommendedBy:
		why = i18n.M("mods.plan.why.recommended_by", "mod", p.ident(c.Why.Of))
	case mods.WhyFromSave:
		why = i18n.M("mods.plan.why.from_save")
	case mods.WhyNotInSave:
		why = i18n.M("mods.plan.why.not_in_save")
	case mods.WhyOnlyNeededBy:
		why = i18n.M("mods.plan.why.only_needed_by", "mod", p.ident(c.Why.Of))
	}
	if !why.IsZero() {
		what = i18n.M("mods.plan.item.why", "item", what, "why", why)
	}
	if c.Warning == mods.WarnOlderThanSave {
		what = join(what, i18n.M("mods.plan.warn.older"))
	}
	return what
}

// neededBy names every mod in the plan that needs c, the one its reason
// names first (SPEC 9.2).
func (p ModPlanPage) neededBy(c mods.Change) []i18n.Msg {
	out := []i18n.Msg{i18n.M("server.list.names", "names", p.ident(c.Why.Of))}
	for _, o := range p.Plan.Changes {
		if o.Name != c.Why.Of && slices.Contains(p.Plan.Requires[o.Name], c.Name) {
			out = append(out, i18n.M("server.list.names", "names", p.ident(o.Name)))
		}
	}
	return out
}

func (p ModPlanPage) conflictText(c mods.Conflict) i18n.Msg {
	switch c.Code {
	case mods.ConflictIncompatible:
		return i18n.M("mods.conflict.incompatible", "mod", p.ident(c.Mod), "other", p.ident(c.Other))
	case mods.ConflictSpaceAgeOff:
		if c.Other == "" {
			return i18n.M("mods.conflict.space_age_save", "mod", p.ident(c.Mod))
		}
		return i18n.M("mods.conflict.space_age_off", "mod", p.ident(c.Mod), "other", p.ident(c.Other))
	case mods.ConflictNoRelease:
		return i18n.M("mods.conflict.no_release", "mod", p.ident(c.Mod), "needs", needsText(c.Needs))
	case mods.ConflictNoSuchRelease:
		return i18n.M("mods.conflict.no_such_release", "mod", p.ident(c.Mod), "version", c.Version)
	case mods.ConflictVersion:
		return i18n.M("mods.conflict.version", "mod", p.ident(c.Mod), "version", c.Version, "needs", needsText(c.Needs))
	case mods.ConflictNotOnPortal:
		return i18n.M("mods.conflict.not_on_portal", "mod", p.ident(c.Mod))
	case mods.ConflictRequiredBy:
		return i18n.M("mods.conflict.required_by", "mod", p.ident(c.Mod), "other", p.ident(c.Other))
	case mods.ConflictBuiltIn:
		return i18n.M("mods.conflict.built_in", "mod", p.ident(c.Mod))
	case mods.ConflictLocal:
		return i18n.M("mods.conflict.local", "mod", p.ident(c.Mod))
	case mods.ConflictNotInstalled:
		return i18n.M("mods.conflict.not_installed", "mod", p.ident(c.Mod))
	case mods.ConflictBadDep:
		return i18n.M("mods.conflict.bad_dependency", "mod", p.ident(c.Mod), "text", c.Text)
	case mods.ConflictTooComplex:
		return i18n.M("mods.conflict.too_complex")
	}
	return i18n.M("mods.conflict.bad_request")
}

// needsText lists the version constraints, such as "base >= 2.0 (from
// space-exploration)".
func needsText(needs []mods.Need) string {
	parts := make([]string, len(needs))
	for i, n := range needs {
		parts[i] = strings.TrimSpace(n.Op+" "+n.Version) + " (" + n.By + ")"
	}
	return strings.Join(parts, ", ")
}

// Choice is the answer the form holds for an unresolved mod; upload by
// default (SPEC 9.10).
func (p ModPlanPage) Choice(name string) string {
	if c, ok := p.Form.Choices[name]; ok {
		return string(c)
	}
	return string(mods.ChoiceUpload)
}

// UploadedFor reports whether the staged zip answers name's upload.
func (p ModPlanPage) UploadedFor(name string) bool {
	return p.Form.Staged != "" && p.Uploaded.Name == name
}
