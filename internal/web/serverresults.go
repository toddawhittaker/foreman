package web

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/world"
)

// How the last action on the Server page ended, and the next step it offers
// as a control: undo after a change, recovery after a crash loop
// (SPEC 17.9, VISION principle 1).

// Offer is a link to an action's confirmation page.
type Offer struct {
	Path  string
	Label i18n.Msg
	// Post makes the offer a button that posts to Path, for a fix whose
	// state the server works out again rather than carry in the address.
	Post bool
	// At is when the snapshot the offer restores was taken, or zero.
	At time.Time
}

// Plan says the offer opens the mods plan, which Foreman's own page loads
// with htmx: over plain HTTP the review page works a plan out at once only
// for an htmx request (SPEC 14.7, 14.10).
func (o Offer) Plan() bool { return isPlanPath(o.Path) }

// isPlanPath reports whether p is a mods plan page, or the post that opens
// one for the mods the portal no longer offers.
func isPlanPath(p string) bool {
	u, err := url.Parse(p)
	if err != nil {
		return false
	}
	s := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	return (len(s) == 4 || len(s) == 5 && s[4] == "gone") && s[0] == "worlds" && s[1] != "" && s[2] == "mods" && s[3] == "plan"
}

// RecoverRestore offers to restore the newest "Before start anyway"
// snapshot after a crash loop, or is nil.
func (p ServerPage) RecoverRestore() *Offer {
	sn := p.StartAnywaySnap
	if !p.CrashLooping() || sn == nil {
		return nil
	}
	return &Offer{Path: withReturn(restorePath(p.World.ID, sn.Name), PathServer), Label: i18n.M("server.recover.restore", "label", snapshotLabelArg(*sn), "time", momentUTC(sn.TakenAt)), At: sn.TakenAt}
}

// CrashMessage is the crash box's sentence (SPEC 8.7).
func (p ServerPage) CrashMessage() i18n.Msg {
	return crashMsg(p.Status.State == game.StateCrashLooping, !p.CrashLeads(), p.Status.LastCrash, p.Status.Crash)
}

// CrashCause names the crash's reason in plain words, or is zero when
// Foreman cannot name it (SPEC 8.7).
func (p ServerPage) CrashCause() i18n.Msg { return crashCause(p.Status.Crash) }

// GeneratePath and ImportPath are the ways to make a first world, which
// the page offers while no world is active (SPEC 17.9, DESIGN "Empty
// states").
func (ServerPage) GeneratePath() string { return PathGenerate }
func (ServerPage) ImportPath() string   { return PathImport }

// switchBackOffer is the way back from the last switch: from a failed or
// unfinished one (SwitchBack), or else from one that worked, while Foreman
// still holds its result. A restart of Foreman forgets the latter
// (SPEC 7.9, 17.9).
func (p ServerPage) switchBackOffer() *SwitchOffer {
	if id := p.switchBackTarget(); id != "" {
		return p.switchOffer(id)
	}
	return nil
}

// switchBackTarget is the world switchBackOffer is about, archived or not.
func (p ServerPage) switchBackTarget() string {
	if id := p.switchBackFrom(); id != "" {
		return id
	}
	if p.Busy() || !p.HaveResult || p.Result.Action != game.AuditSwitch || p.Result.Err != nil {
		return ""
	}
	return p.Result.From
}

// RecoverSwitch offers the switch back after a crash loop, or is nil.
func (p ServerPage) RecoverSwitch() *SwitchOffer {
	if !p.CrashLooping() {
		return nil
	}
	return p.switchBackOffer()
}

// ArchivedSwitchBack is the world RecoverSwitch would offer, when it is
// archived and so cannot be, with a link to its page to unarchive it (SPEC 5.9).
func (p ServerPage) ArchivedSwitchBack() *SwitchOffer {
	id := p.switchBackTarget()
	if !p.CrashLooping() || id == "" || !p.ArchivedWorlds[id] {
		return nil
	}
	return &SwitchOffer{Path: worldPath(id), Name: p.name(id)}
}

// LoneSwitchBack is SwitchBack when the crash box does not already offer it.
func (p ServerPage) LoneSwitchBack() *SwitchOffer {
	if p.CrashLooping() {
		return nil
	}
	return p.SwitchBack()
}

// cancelled reports whether the last action ended because its stop
// countdown was cancelled, which changed nothing (SPEC 7.6).
func (p ServerPage) cancelled() bool {
	return p.HaveResult && errors.Is(p.Result.Err, game.ErrStopCancelled)
}

// cancelledByOperation returns the result of a stop countdown's action from
// the finished operation, for the moment after the cancel when the run has
// ended in the controller but its result is not stored yet (SPEC 7.6). The
// operation names it, so its toast keeps one key on every update and once the
// result is stored; now only stands in for when it ended.
func cancelledByOperation(st game.Status, now time.Time) (actionResult, bool) {
	o := st.Operation
	if o == nil || !o.Done || !strings.Contains(o.Error, game.ErrStopCancelled.Error()) {
		return actionResult{}, false
	}
	res := actionResult{Action: o.Action, Err: game.ErrStopCancelled, At: now, Op: o.ID}
	if o.Switch != nil {
		res.Target, res.From = o.Switch.To, o.Switch.From
	}
	return res, true
}

// stopDone says a stop that ended a start worked (SPEC 7.6).
var stopDone = i18n.M("server.done.stop")

// otherError says an action asked for during another did not finish, and
// why.
func otherError(action string, why i18n.Msg) i18n.Msg {
	return i18n.M(serverActionOf(action).other.Key, "why", why)
}

// cancelledMsg says an action's stop countdown was cancelled, which changed
// nothing, and short for a screen reader (SPEC 7.6). A switch's msg is zero:
// its words name the worlds, which only Done has.
func cancelledMsg(action string) (msg, short i18n.Msg) {
	a := serverActionOf(action)
	if action == game.AuditSwitch {
		return i18n.Msg{}, a.cancelledSay
	}
	return a.cancelled, a.cancelledSay
}

// OtherErrors words the errors of the actions asked for while another ran.
func (p ServerPage) OtherErrors() []i18n.Msg {
	var out []i18n.Msg
	for _, res := range p.Others {
		if res.Err == nil {
			continue
		}
		out = append(out, otherError(res.Action, failureText(res.Err)))
	}
	return out
}

// stopAsked reports whether err is a start a stop the admin asked for ended
// (SPEC 7.6).
func stopAsked(err error) bool {
	se, ok := errors.AsType[*game.StartError](err)
	return ok && se.Kind == game.StartStopAsked
}

// stopWon is the stop that ended the last result's start and then worked:
// the stop wins, so its success is the page's Done (SPEC 7.6). It was asked
// for while the start ran, so it is among the Others.
func (p ServerPage) stopWon() (actionResult, bool) {
	if !p.HaveResult || !stopAsked(p.Result.Err) {
		return actionResult{}, false
	}
	for _, res := range p.Others {
		if res.Action == game.AuditStop && res.Err == nil {
			return res, true
		}
	}
	return actionResult{}, false
}

// Done says what the last action did, when that is not otherwise visible,
// or is zero.
func (p ServerPage) Done() i18n.Msg {
	if !p.HaveResult {
		return i18n.Msg{}
	}
	if _, ok := p.stopWon(); ok {
		return stopDone
	}
	a := serverActionOf(p.Result.Action)
	if p.cancelled() {
		if p.Result.Action == game.AuditSwitch {
			return i18n.M(a.cancelled.Key, "to", p.name(p.Result.Target), "world", p.World.Name)
		}
		return a.cancelled
	}
	if p.Result.Err != nil || a.done == nil {
		return i18n.Msg{}
	}
	return a.done(p)
}

// modResult is what a mod change's result keeps from its plan: the
// changes, to say what changed, and the plan's page, to try it again
// (SPEC 9.14, 17.9). Retry is "" when the plan cannot be opened again, as
// when it used an uploaded zip, which is gone after the change.
type modResult struct {
	Changes []mods.Change
	Retry   string
	// Since is when the snapshot the change reused was taken, before an
	// earlier change of the same run (SPEC 9.4); zero when it took its own.
	Since time.Time
	// Titles are the installed mods' titles by name, set when the page is
	// drawn; a mod with none shows by its name (SPEC 9.15).
	Titles map[string]string
}

// mod is a mod as a sentence names it: its title, or its name when it has
// none, never translated.
func (r modResult) mod(name string) i18n.Fragment { return i18n.Ident(cmp.Or(r.Titles[name], name)) }

// modsDoneNamed is how many mods a Done message names before "and N more".
const modsDoneNamed = 3

// modsDone says what a finished mod change did to world, then the snapshot
// it took first, or the earlier one it kept (SPEC 9.4, 17.9). A change with
// no mod in it, such as a settings upload, keeps the plain sentence.
func modsDone(res modResult, world string) i18n.Msg {
	label := i18n.M("worlds.snapshot.label.before_mods")
	what := modsChanged(res, world)
	switch {
	case !res.Since.IsZero() && what.IsZero():
		what = i18n.M("server.mods_done.changed", "world", world)
	case what.IsZero():
		return i18n.M("mods.done", "world", world, "label", label)
	}
	if !res.Since.IsZero() {
		return join(what, i18n.M("server.mods_done.kept", "label", label, "time", momentUTC(res.Since)))
	}
	return join(what, i18n.M("server.mods_done.snapshot", "label", label))
}

// modUndoSnapshot is the snapshot that undoes a mod change, given the
// world's newest mod snapshot and its open run of mod changes from before
// it (SPEC 9.4, 17.9), and when that run began if the change continued it.
// It is "" when no snapshot undoes the change: a refusal touches nothing,
// and a failure that left the run's files as they were changed nothing.
func (s *server) modUndoSnapshot(id string, err error, newest string, run world.Snapshot, inRun bool) (string, time.Time) {
	now, open := s.worlds.ModRunSnapshot(id)
	switch {
	case err == nil && open && inRun && now.Name == run.Name:
		return now.Name, run.TakenAt
	case err == nil && open:
		return now.Name, time.Time{}
	}
	if after := s.newestModSnapshot(id); after != "" && after != newest {
		return after, time.Time{}
	}
	// The change reused the run's snapshot and then changed the files without
	// recording the run, so that snapshot still undoes it.
	if inRun && !open && (err == nil || !game.IsRefusal(err)) {
		return run.Name, run.TakenAt
	}
	return "", time.Time{}
}

// modsUndo offers the snapshot that undoes a mod change; after a run of
// changes it names when the run began, since it undoes them all (SPEC 9.4).
// ret is the page that offers it, which the restore returns to.
func modsUndo(id string, res actionResult, ret string) *Offer {
	if res.Undo == "" {
		return nil
	}
	label := i18n.M("mods.undo")
	if !res.Mods.Since.IsZero() {
		label = i18n.M("server.undo.mods_since", "time", momentUTC(res.Mods.Since))
	}
	return &Offer{Path: withReturn(restorePath(id, res.Undo), ret), Label: label}
}

// modActs are the kinds of change a Done message names, in the order a
// mixed change counts them.
var modActs = []mods.Action{mods.ActInstall, mods.ActUpgrade, mods.ActDowngrade, mods.ActEnable, mods.ActDisable, mods.ActRemove}

// modActDone is the sentence of a change of one kind.
func modActDone(act mods.Action, items i18n.Msg, world string) i18n.Msg {
	switch act {
	case mods.ActInstall:
		return i18n.M("server.mods_done.install", "mods", items, "world", world)
	case mods.ActUpgrade:
		return i18n.M("server.mods_done.upgrade", "mods", items, "world", world)
	case mods.ActDowngrade:
		return i18n.M("server.mods_done.downgrade", "mods", items, "world", world)
	case mods.ActEnable:
		return i18n.M("server.mods_done.enable", "mods", items, "world", world)
	case mods.ActDisable:
		return i18n.M("server.mods_done.disable", "mods", items, "world", world)
	}
	return i18n.M("server.mods_done.remove", "mods", items, "world", world)
}

// modActCount counts the mods of one kind in a mixed change.
func modActCount(act mods.Action, n int) i18n.Msg {
	switch act {
	case mods.ActInstall:
		return i18n.M("server.mods_done.count.install", "count", n)
	case mods.ActUpgrade:
		return i18n.M("server.mods_done.count.upgrade", "count", n)
	case mods.ActDowngrade:
		return i18n.M("server.mods_done.count.downgrade", "count", n)
	case mods.ActEnable:
		return i18n.M("server.mods_done.count.enable", "count", n)
	case mods.ActDisable:
		return i18n.M("server.mods_done.count.disable", "count", n)
	}
	return i18n.M("server.mods_done.count.remove", "count", n)
}

// modsChanged names the mods a change of one kind touched ("Installed a,
// b and c in Base."), or counts each kind of a mixed one ("Changed 12 mods
// in Base: 9 updated, 3 installed."). It is zero when no mod changed.
func modsChanged(res modResult, world string) i18n.Msg {
	by := map[mods.Action][]mods.Change{}
	n := 0
	for _, c := range res.Changes {
		if slices.Contains(modActs, c.Action) {
			by[c.Action] = append(by[c.Action], c)
			n++
		}
	}
	if n == 0 {
		return i18n.Msg{}
	}
	var kinds []i18n.Msg
	for _, act := range modActs {
		if cs := by[act]; len(by) == 1 && len(cs) > 0 {
			return modActDone(act, modItems(res, act, cs), world)
		} else if len(cs) > 0 {
			kinds = append(kinds, modActCount(act, len(cs)))
		}
	}
	return i18n.M("server.mods_done.many", "count", n, "world", world, "kinds", listMsg(kinds))
}

// modItems lists up to modsDoneNamed mods, with the version a changed
// version went to, and how many more there are.
func modItems(res modResult, act mods.Action, cs []mods.Change) i18n.Msg {
	var items []i18n.Msg
	for _, c := range cs[:min(len(cs), modsDoneNamed)] {
		if act == mods.ActUpgrade || act == mods.ActDowngrade {
			items = append(items, i18n.M("server.mods_done.to", "mod", res.mod(c.Name), "version", c.To))
		} else {
			items = append(items, i18n.M("server.list.names", "names", res.mod(c.Name)))
		}
	}
	if len(cs) > modsDoneNamed {
		return i18n.M("server.list.more", "names", listMsg(items), "count", len(cs)-modsDoneNamed)
	}
	return andNames(items)
}

// modsFailure words a mod change that failed (SPEC 9.12, 17.9). A failed
// download names the mod and version, says nothing was changed and
// whether world kept running, and offers the next step as a control: the
// account page for a refused login, else trying the same plan again. Back
// is where the account page returns when there is no plan to return to.
// A file over the size limit gets a link to the limit for an admin and a
// sentence for anyone else, and no Try again, since the file is as large
// next time (SPEC 14.10). Any other failure keeps its usual words and no fix.
func modsFailure(err error, res modResult, world string, state game.State, back string, admin bool) (i18n.Msg, *Offer) {
	account := &Offer{Path: accountLink(cmp.Or(res.Retry, back)), Label: i18n.M("server.mods_failed.account")}
	if errors.Is(err, game.ErrNoModFetcher) {
		return failureText(err), account
	}
	de, ok := errors.AsType[*game.ModDownloadError](err)
	if !ok {
		return failureText(err), nil
	}
	mod, version := res.mod(de.Mod), de.Version
	tooLarge, _ := errors.AsType[*modportal.TooLargeError](err)
	var what i18n.Msg
	switch {
	case errors.Is(err, modportal.ErrChecksum):
		what = i18n.M("server.mods_failed.checksum", "mod", mod, "version", version)
	case errors.Is(err, modportal.ErrUnauthorized):
		what = i18n.M("server.mods_failed.unauthorized", "mod", mod, "version", version)
	case errors.Is(err, modportal.ErrNotOnPortal):
		what = i18n.M("server.mods_failed.gone", "mod", mod, "version", version)
	case tooLarge != nil:
		what = tooLargeMsg(mod, version, tooLarge)
	default:
		what = i18n.M("server.mods_failed.download", "mod", mod, "version", version)
	}
	// The download comes before the stop, so the game is as it was.
	switch state {
	case game.StateRunning:
		what = join(what, i18n.M("server.mods_failed.kept_running", "world", world))
	case game.StateStopped:
		what = join(what, i18n.M("server.mods_failed.stayed_stopped", "world", world))
	default:
		what = join(what, i18n.M("server.mods_failed.unchanged"))
	}
	switch {
	case errors.Is(err, modportal.ErrUnauthorized):
		return what, account
	case tooLarge != nil && admin:
		return what, &Offer{Path: generalPath() + "#" + modUploadFieldID, Label: i18n.M("mods.error.too_large_fix")}
	case tooLarge != nil:
		return join(what, i18n.M("mods.error.too_large_ask")), nil
	case res.Retry != "":
		return what, &Offer{Path: res.Retry, Label: i18n.M("server.mods_failed.try_again")}
	}
	return what, nil
}

// DoneAt is when the action in the Done message ended.
func (p ServerPage) DoneAt() time.Time { return p.Result.At }

// MapNote says a mod change on a Ready world ended well: step 4's controls
// come from the mods, so its saved settings may need a look (SPEC 5.6).
func (p ServerPage) MapNote() bool {
	return p.Ready && p.Result.Action == game.AuditMods && !p.Done().IsZero()
}

// MapSettingsPath is step 4 of Generate, the Ready world's Change setup.
func (p ServerPage) MapSettingsPath() string { return newMapPath(p.World.ID) }

// DismissPath is where the Done message's close button posts.
func (p ServerPage) DismissPath() string { return worldURL(PathGameDismiss, p.World.ID) }

// Undo offers to undo the change the Done message reports, at its own
// confirmation page (VISION principle 1, SPEC 17.9), or is nil.
func (p ServerPage) Undo() *Offer {
	if p.Done().IsZero() || p.cancelled() {
		return nil
	}
	switch p.Result.Action {
	case game.AuditRestore:
		if p.Result.Undo != "" {
			return &Offer{Path: withReturn(restorePath(p.World.ID, p.Result.Undo), PathServer), Label: i18n.M("server.undo.restore")}
		}
	case game.AuditRollback:
		if p.Result.Undo != "" {
			return &Offer{Path: withReturn(restorePath(p.World.ID, p.Result.Undo), PathServer), Label: i18n.M("server.undo.rollback")}
		}
	case game.AuditMods:
		return modsUndo(p.World.ID, p.Result, PathServer)
	case game.AuditUpdate:
		if r := p.Rollback; r != nil {
			return &Offer{Path: r.Path, Label: i18n.M("server.undo.update", "version", r.Version)}
		}
	case game.AuditSwitch:
		// After a crash loop the crash box offers it instead.
		if o := p.switchBackOffer(); o != nil && !p.CrashLooping() {
			return &Offer{Path: o.Path, Label: i18n.M("server.switch_back", "world", o.Name)}
		}
	}
	return nil
}

// labelled puts a message's leading word, such as "Error:", before it.
func labelled(label, text i18n.Msg) i18n.Msg {
	return i18n.M("server.labelled", "label", label, "text", text)
}

// resultAnnouncement is what a live page reads out for the results the
// page shows: errors first, then a restore that finished (DESIGN 7.5). It
// is zero when there is nothing to say.
func resultAnnouncement(p ServerPage) i18n.Msg {
	said := failureSaid(p)
	for _, e := range p.OtherErrors() {
		said = append(said, labelled(i18n.M("common.error.label"), e))
	}
	_, stopWon := p.stopWon()
	switch {
	case p.cancelled():
		_, short := cancelledMsg(p.Result.Action)
		said = append(said, short)
	case stopWon:
		said = append(said, stopDone)
	case !p.Done().IsZero() && p.Result.Action == game.AuditMods:
		// Which mods changed is the news; the snapshot is said on the page.
		what := modsChanged(p.Result.Mods, p.World.Name)
		if what.IsZero() {
			what = serverActions[game.AuditMods].doneSay
		}
		said = append(said, what)
	case !p.Done().IsZero():
		said = append(said, serverActionOf(p.Result.Action).doneSay)
	}
	if len(said) == 0 {
		return i18n.Msg{}
	}
	return join(said[0], said[1:]...)
}

// failureSaid is what a live page reads out for a failed result, which stays
// on the page rather than in a toast.
func failureSaid(p ServerPage) []i18n.Msg {
	f := p.Failure()
	if f == nil {
		return nil
	}
	msg := f.Message
	if f.Next != nil {
		msg = join(msg, f.Next.Label)
	}
	said := []i18n.Msg{labelled(f.Word(), msg)}
	if f.Anyway != nil {
		said = append(said, f.Anyway.Offer)
	}
	return said
}

// failureKey names the failed result the page shows, or is "" when it
// shows none. Like a toast's key, it names the result, never the state.
func (p ServerPage) failureKey() string {
	if p.Failure() == nil {
		return ""
	}
	return resultKey("failed", p.Result.At)
}

// failureAnnouncement is failureSaid as one sentence, zero when nothing
// failed. A live page reads it out when the result changes; the result's
// other words are toasts, which read themselves out (DESIGN 6).
func failureAnnouncement(p ServerPage) i18n.Msg {
	said := failureSaid(p)
	if len(said) == 0 {
		return i18n.Msg{}
	}
	return join(said[0], said[1:]...)
}

// resultToasts are the results the plate sums up as toasts: the Done
// message with the time it finished, the errors of actions asked for during another, and a download
// that worked (DESIGN 6, "Toasts"). A failure stays in the plate, since it
// carries its next steps. Each toast's key names its result, never the
// page's state, so a live page sends it once however the state moves.
func (p ServerPage) resultToasts() []Toast {
	var out []Toast
	if d := p.Done(); !d.IsZero() {
		at := p.Result.At
		if stop, ok := p.stopWon(); ok {
			at = stop.At
		}
		key := resultKey("done", at)
		if p.cancelled() {
			key = "cancelled." + strconv.FormatUint(p.Result.Op, 10)
		}
		// The time is a <time> element, so time.js shows it in the
		// browser's zone (SPEC 17.11).
		out = append(out, Toast{Text: i18n.M("server.done.box", "message", d, "time", momentUTC(at)), Key: key})
	}
	for _, res := range p.Others {
		if res.Err != nil {
			out = append(out, Toast{Error: true, Text: otherError(res.Action, failureText(res.Err)), Key: resultKey("other", res.At)})
		}
	}
	if d, at := p.downloaded(); !d.IsZero() {
		out = append(out, Toast{Text: d, Key: resultKey("download", at)})
	}
	if at, ok := p.scheduleRestarted(); ok {
		out = append(out, Toast{Text: i18n.M("server.done.box", "message", i18n.M("server.done.restart_scheduled"), "time", momentUTC(at)), Key: resultKey("scheduled", at)})
	}
	// The load after the admin's own action came with ownResultQuery, and
	// the reload after a switch with movedParam; once a toast shows, they
	// leave the address, so a reload shows none.
	for i := range out {
		out[i].Drop = dropOwnResult
	}
	return out
}

// scheduleRestarted is when today's scheduled restart of this world ended,
// for its Done message, unless another operation or a newer result has the
// card (SPEC 7.12, DESIGN 8.15).
func (p ServerPage) scheduleRestarted() (time.Time, bool) {
	at := p.Schedule.RestartedAt
	if !p.scheduleHere(schedule.PhaseRestarted) || p.Busy() || (p.HaveResult && p.Result.At.After(at)) {
		return time.Time{}, false
	}
	return at, true
}

// dropOwnResult is the parameters a result toast takes out of the address.
var dropOwnResult = []string{"result", movedParam}

func resultKey(kind string, at time.Time) string {
	return kind + "." + strconv.FormatInt(at.UnixNano(), 10)
}

// ResultToasts are resultToasts less those a page has shown already, so a
// load after the toast shows none; the result stays for its Undo row and
// Switch back offer (DESIGN 6, "Toasts").
func (p ServerPage) ResultToasts() []Toast {
	var out []Toast
	for _, t := range p.resultToasts() {
		if _, shown := p.Toasted[t.Key]; !shown {
			out = append(out, t)
		}
	}
	return out
}

// toasts: the plate's results, then the admin's last player action, whose
// Undo stays under the players list (DESIGN 8.12).
func (p ServerPage) toasts() []Toast {
	if !p.HasWorld {
		return nil
	}
	out := p.ResultToasts()
	if r := p.PlayerDone(); r != nil {
		out = append(out, Toast{Text: withReply(r.Done(), r.Reply)})
	}
	if r := p.PlayerFailed(); r != nil {
		out = append(out, Toast{Error: true, Text: withReply(r.Error, r.Reply)})
	}
	out = append(out, p.ScheduleDone...)
	return append(out, p.Restored...)
}

// withReply adds the game's own answer, in English, after a player action's
// sentence.
func withReply(m i18n.Msg, reply string) i18n.Msg {
	if reply == "" {
		return m
	}
	return join(m, i18n.M("server.problem.other", "text", reply))
}
