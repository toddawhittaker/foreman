package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/world"
)

// ServerPage is the server's status and controls for the active world
// (SPEC 7.1, 7.2, 8.1, DESIGN 7.5, 7.6).
type ServerPage struct {
	// Restored says a restore begun here was done (restoredToast).
	Restored []Toast
	// ScheduleDone says what a skip of the next restart, or its undo, did
	// (SPEC 7.12, 17.9).
	ScheduleDone []Toast
	World        world.Summary
	HasWorld     bool
	// Admin says the viewer may change Foreman's settings, so a failure can
	// link to one.
	Admin bool
	// RecentSnapshots is the world's newest snapshots, newest first; only
	// the page load fills it, so live updates never read the disk for it.
	RecentSnapshots []world.Snapshot
	// RecentFailed is true when the snapshots could not be read, so the card
	// offers only the link to them rather than saying there are none.
	RecentFailed bool
	Status       game.Status
	// Players is who is online, when PlayersKnown; PlayersError says the
	// game could not be asked.
	Players      []game.Player
	PlayersKnown bool
	PlayersError bool
	// Result is how the last action ended, when HaveResult.
	Result     actionResult
	HaveResult bool
	// Ready says the world's map settings are saved and it has no save yet,
	// so a mod change may leave them stale (SPEC 5.6).
	Ready bool
	// Others are the actions asked for while it ran, shown apart.
	Others []actionResult
	// Toasted marks the result toasts a page has shown, by key, which a page
	// drawn later leaves out (DESIGN 6, "Toasts").
	Toasted map[string]toastMark
	// ToastSeq names this page load (gameRuns.pageToasts): a toast marked
	// later by another page was not shown here, so this page's stream sends it.
	ToastSeq uint64
	// LiveToasts are the result toasts a live update brings, new to its page.
	LiveToasts []Toast
	// WorldNames holds the names of the worlds a switch, or the notice of
	// an unfinished one, speaks of, by id.
	WorldNames map[string]string
	// ArchivedWorlds marks the worlds in WorldNames that are archived, so
	// no offer to switch to one is made (SPEC 5.9).
	ArchivedWorlds map[string]bool
	// Image is the game image the world runs, and ImageMissing whether
	// Docker lacks it; both are looked up only while the game can start
	// (SPEC 3.7).
	Image        string
	ImageMissing bool
	// Now is when the page was built, for the countdown's time left.
	Now time.Time
	// Rollback undoes an update that worked or that failed after setting
	// the version (SPEC 10.4); set only then.
	Rollback *RollbackOffer
	// StartAnywaySnap is the newest "Before start anyway" snapshot, which a
	// crash loop offers to restore (SPEC 17.9); set only while crash-looping.
	StartAnywaySnap *world.Snapshot
	// JoinAddress is the host:port players join, from FOREMAN_PUBLIC_ADDRESS;
	// "" hides the line (SPEC 3.2).
	JoinAddress string
	// Live is set for a live update, whose facts also carry the heading's
	// state badge out of band (DESIGN 7.5).
	Live bool
	// ModsNotice says the page loads its line about mods players cannot get
	// (SPEC 9.3), which needs the mod portal.
	ModsNotice bool
	// LoadsNext names the save chosen to load at the next start when it is
	// not the newest; "" when the newest loads (SPEC 7.11, 17.7).
	LoadsNext string
	// PlayerResult is the admin's last player action from this page, shown
	// once (DESIGN 8.12); nil when there is none.
	PlayerResult *PlayerResult
	// Lists is what the player rows read from the world's lists while the
	// game runs (DESIGN 8.12).
	Lists PlayerLists
	// OfflineActions is true when the rows of players who are not online
	// offer ban, unban and admin: through the running game, or the world's
	// list files while no game runs (SPEC 8.2, 8.3).
	OfflineActions bool
	// Schedule is where the restart schedule stands (DESIGN 8.15).
	Schedule schedule.State
	// StopSeconds is the stop countdown setting, which the go-ahead box of a
	// refusal repeats (SPEC 7.6).
	StopSeconds int
	// SavePlayers is the world's players record as the page shows it (SPEC
	// 8.15), when HaveSavePlayers; a view that could not be read is left out.
	SavePlayers     game.SavePlayersView
	HaveSavePlayers bool
	// CrashMods is the world's installed mods, read only while the crash
	// names a mod, so CrashCause names it only when it is the world's (SPEC
	// 8.7, 14.6).
	CrashMods []world.InstalledMod
	// ResultMods is the installed mods of the world the last result
	// started, read only while its failed start names a mod, so Failure
	// names it as CrashCause does (SPEC 7.3, 8.7, 14.6).
	ResultMods []world.InstalledMod
}

// navPage marks a nav item as the page itself rather than a page inside its
// section, so the layout can tell aria-current "page" from "true" (DESIGN 6).
// The layout writes the same suffix.
const navPage = "#page"

func (ServerPage) templateName() string { return "server" }
func (ServerPage) navItem() string      { return PathServer + navPage }

func (p ServerPage) liveURL() string {
	if !p.HasWorld {
		return ""
	}
	// The stream reloads the mods notice once an operation the page has not
	// seen ends (SPEC 9.3), sends the result toasts it has not shown
	// (DESIGN 6), and reads out a state the page does not show (DESIGN 7.5).
	q := url.Values{}
	if o := p.Status.Operation; o != nil && o.Done {
		q.Set(doneOpParam, strconv.FormatUint(o.ID, 10))
	}
	if p.ToastSeq > 0 {
		q.Set(toastSeqParam, strconv.FormatUint(p.ToastSeq, 10))
	}
	// It reads out a failure the page does not show, with its reason
	// (DESIGN 7.5).
	q.Set(shownFailureParam, p.failureKey())
	// It reads out who joined or left before it opened (SPEC 8.1, 16.3),
	// when the page knows who it lists.
	if v := p.ListedOnline(); v != nil {
		q.Set(shownOnlineParam, *v)
	}
	return gameEventsURL(p.World.ID, p.Status.State, q)
}

// ListedOnline is who the players panel lists online, as the stream's
// address names them, or nil when the list is not known or is past the
// address's bounds. The panel carries it, so live.js keeps the address in
// step with what the page shows, as it does the state: a stream htmx opens
// again with no Last-Event-ID, such as after Back from the mods plan,
// compares with that, not with the page as it was drawn (SPEC 16.3).
func (p ServerPage) ListedOnline() *string {
	if !p.onlineListKnown() {
		return nil
	}
	v, ok := shownOnlineValue(p.onlineNames())
	if !ok {
		return nil
	}
	return &v
}

// onlineListKnown is true when the players panel's list of who is online is
// known: the game's players were read, or no game is up for anyone to be on.
// A panel that lists nobody because the read failed, or because the state
// is not known, is not saying that nobody is on.
func (p ServerPage) onlineListKnown() bool {
	return p.PlayersKnown || p.Status.State == game.StateStopped || p.Status.State == game.StateStarting
}

// Paths the server page links and posts to.
func (p ServerPage) WorldPath() string     { return worldPath(p.World.ID) }
func (p ServerPage) SavesPath() string     { return savesPath(p.World.ID) }
func (p ServerPage) SnapshotsPath() string { return snapshotsPath(p.World.ID) }
func (p ServerPage) StartPath() string     { return worldURL(PathGameStart, p.World.ID) }
func (p ServerPage) StopPath() string      { return worldURL(PathGameStop, p.World.ID) }
func (p ServerPage) RestartPath() string   { return worldURL(PathGameRestart, p.World.ID) }
func (p ServerPage) ForceStopPath() string { return worldURL(PathGameForce, p.World.ID) }
func (p ServerPage) PullPath() string      { return worldURL(PathGamePull, p.World.ID) }
func (p ServerPage) ConsolePath() string   { return consolePath(p.World.ID, "") }
func (p ServerPage) SnapshotPath() string  { return worldURL(PathGameSnapshot, p.World.ID) }

// ShowPlayTime is true when the page says something about the save's play
// time: its figure, or that the save is being read (SPEC 8.15). With no
// record, nothing is shown, so no figure is invented.
func (p ServerPage) ShowPlayTime() bool {
	return p.HaveSavePlayers && (p.SavePlayers.GameTimeKnown || p.SavePlayers.State == game.SavePlayersReading)
}

// PlayTimeKnown is true when the save's play time is a figure.
func (p ServerPage) PlayTimeKnown() bool { return p.HaveSavePlayers && p.SavePlayers.GameTimeKnown }

// PlayTime is the save's total play time in hours and minutes. Hours are not
// folded into days: a world's total is long, and the figure is what /time
// says (SPEC 8.15).
func (p ServerPage) PlayTime() i18n.Msg {
	m := int(p.SavePlayers.GameTime / time.Minute)
	return i18n.M("server.playtime.value", "hours", m/60, "minutes", m%60)
}

// ShowSavePlayers is true when there are players to count: a save not read
// yet has none, and the page never counts a guess. A save that cannot be
// read counts the players Foreman tracked itself (Decision 2026-11-29).
func (p ServerPage) ShowSavePlayers() bool {
	return p.HaveSavePlayers && p.SavePlayers.State != game.SavePlayersNone && len(p.SavePlayers.Players) > 0
}

// SavePlayersText says how many players the save has, counted as the Players
// panel counts them so the two agree (SPEC 8.1).
func (p ServerPage) SavePlayersText() i18n.Msg {
	return i18n.M("server.playtime.players", "count", len(p.mergedPlayers()))
}

// SavePlayersLink is the list on the world's Overview page.
func (p ServerPage) SavePlayersLink() string { return worldPath(p.World.ID) + "#" + savePlayersAnchor }

// switchOp returns the switch running now, or nil.
func (p ServerPage) switchOp() *game.SwitchInfo {
	if o := p.Status.Operation; o.Running() {
		return o.Switch
	}
	return nil
}

// ActiveName and ActivePath name and link the active world. During a
// switch that is the new world once it has been made active, though the
// page still follows the old one until the switch ends (SPEC 7.9).
func (p ServerPage) ActiveName() string {
	if sw := p.switchOp(); sw != nil && sw.Presented {
		return p.name(sw.To)
	}
	return p.World.Name
}

func (p ServerPage) ActivePath() string {
	if sw := p.switchOp(); sw != nil && sw.Presented {
		return worldPath(sw.To)
	}
	return p.WorldPath()
}

// Switching says which worlds a running switch is between, or is zero.
func (p ServerPage) Switching() i18n.Msg {
	if sw := p.switchOp(); sw != nil {
		return i18n.M("server.facts.switching_value", "from", p.name(sw.From), "to", p.name(sw.To))
	}
	return i18n.Msg{}
}

// FactsKnown reports whether the run's figures (uptime, save, CPU, memory)
// are true of the active world now. They are not when Docker cannot be
// asked, nor once a switch has made the new world active (SPEC 7.1, 7.9).
func (p ServerPage) FactsKnown() bool {
	if p.Status.State == game.StateUnknown {
		return false
	}
	sw := p.switchOp()
	return sw == nil || !sw.Presented
}

// ShowLoadsNext reports whether the chosen save is shown: not once a switch
// has made another world active, whose choice it is not (SPEC 7.9).
func (p ServerPage) ShowLoadsNext() bool {
	sw := p.switchOp()
	return p.LoadsNext != "" && (sw == nil || !sw.Presented)
}

// StateWord is the badge's word (DESIGN 7.5).
func (p ServerPage) StateWord() i18n.Msg { return stateWord(p.Status.State) }

// Reason says why the state is not known, or is zero.
func (p ServerPage) Reason() i18n.Msg { return unknownMsg(p.Status.Unknown) }

// GameVersion is the version the running game reports, else the world's,
// or "" when the run's facts are not known, as the page and server_status
// then show none (SPEC 7.1, 21.4).
func (p ServerPage) GameVersion() string {
	if !p.FactsKnown() {
		return ""
	}
	if p.Status.GameVersion != "" {
		return p.Status.GameVersion
	}
	return p.World.GameVersion
}

// Running reports whether the game has a run to show uptime for.
func (p ServerPage) Running() bool { return !p.Status.StartedAt.IsZero() }

// Uptime says how long the game has run, in whole minutes, and the same as
// an ISO 8601 duration for the time element.
func (p ServerPage) Uptime() i18n.Msg  { return durationText(p.Status.Uptime) }
func (p ServerPage) UptimeISO() string { return durationISO(p.Status.Uptime) }

// Lamp is the server's state for the main navigation's lamp, which the
// live facts replace (DESIGN 7.5).
func (p ServerPage) Lamp() LiveState {
	return LiveState{State: p.Status.State, Have: true, Name: p.activeName()}
}

// activeName is the name of the world the container presents: this page's,
// or, once a switch from it has presented the new one, that one's, so the top
// bar names it with its state before the page loads again (SPEC 7.9).
func (p ServerPage) activeName() string {
	if o := p.Status.Operation; o != nil && o.Switch != nil && o.Switch.Presented && o.Switch.From == p.World.ID {
		return p.name(o.Switch.To)
	}
	return p.World.Name
}

// CPUMeter is the CPU figure as a meter's fill, 0 to 100, and CPULevel
// names the band it is in: "warn" above 75, "danger" above 90, else "".
func (p ServerPage) CPUMeter() string {
	return strconv.FormatFloat(min(max(p.Status.CPUPercent, 0), 100), 'f', 1, 64)
}

func (p ServerPage) CPULevel() string { return loadLevel(p.Status.CPUPercent) }

// MemoryMeter is the memory figure as a share of the container's limit, 0
// to 100, and MemoryLevel names its band as CPULevel does; HaveMemoryMeter
// is false when Docker gave no limit.
func (p ServerPage) HaveMemoryMeter() bool { return p.Status.MemoryLimit > 0 }

func (p ServerPage) memoryShare() float64 {
	if p.Status.MemoryLimit == 0 {
		return 0
	}
	return min(float64(p.Status.MemoryBytes)/float64(p.Status.MemoryLimit)*100, 100)
}

func (p ServerPage) MemoryMeter() string { return strconv.FormatFloat(p.memoryShare(), 'f', 1, 64) }

func (p ServerPage) MemoryLevel() string { return loadLevel(p.memoryShare()) }

// MemoryShare is the memory figure's share of the limit, as a whole percent.
func (p ServerPage) MemoryShare() int { return int(math.Round(p.memoryShare())) }

// The load levels a gauge warns at: over 75 percent it is high, over 90 very
// high, so a game has room to spare before it slows.
const (
	loadWarnOver   = 75
	loadDangerOver = 90
)

func loadLevel(v float64) string {
	switch {
	case v > loadDangerOver:
		return "danger"
	case v > loadWarnOver:
		return "warn"
	}
	return ""
}

// Busy reports whether an operation is running.
func (p ServerPage) Busy() bool { return p.Status.Operation.Running() }

// The actions the page offers in the current state. An action that would
// be refused is disabled while a transition holds its place, and is
// otherwise left out; ActionsNote says why (DESIGN 7.1).
func (p ServerPage) CanStart() bool {
	s := p.Status.State
	return !p.Busy() && (s == game.StateStopped || s == game.StateCrashLooping)
}

// downloading reports whether the game image is being downloaded now.
func (p ServerPage) downloading() bool {
	return p.Status.Download.Running()
}

// ImageNote says, before any Start, that the world cannot start until its
// game image is downloaded, or is "" (SPEC 3.7). Start is then replaced by
// the download. A failed start that said so already needs no second note.
func (p ServerPage) ImageNote() i18n.Msg {
	if !p.ImageMissing || !p.CanStart() || p.downloading() {
		return i18n.Msg{}
	}
	if f := p.Failure(); f != nil && f.Download {
		return i18n.Msg{}
	}
	return i18n.M("server.image.missing_note", "world", p.World.Name, "image", p.Image)
}

// OffersDownload reports whether the page offers the game image download:
// when the image is missing before a start, or after a start refused for it.
func (p ServerPage) OffersDownload() bool {
	if p.Busy() || p.downloading() {
		return false
	}
	if p.ImageMissing && p.CanStart() {
		return true
	}
	f := p.Failure()
	return f != nil && f.Download
}

// Downloaded confirms a download that worked, while the world waits to
// start, or is zero.
func (p ServerPage) Downloaded() i18n.Msg {
	m, _ := p.downloaded()
	return m
}

// downloaded is Downloaded and when that download ended.
func (p ServerPage) downloaded() (i18n.Msg, time.Time) {
	if !p.CanStart() || p.ImageMissing || p.Image == "" {
		return i18n.Msg{}, time.Time{}
	}
	results := p.Others
	if p.HaveResult {
		results = append([]actionResult{p.Result}, results...)
	}
	for _, res := range results {
		if res.Action == game.AuditImageDownload && res.Err == nil {
			return i18n.M("server.image.downloaded", "image", p.Image, "world", p.World.Name), res.At
		}
	}
	return i18n.Msg{}, time.Time{}
}

// switchRefused reports whether the last result is a switch that ended
// before it began, so the old world is still active and nothing changed.
func (p ServerPage) switchRefused() bool {
	if !p.HaveResult || p.Result.Action != game.AuditSwitch || p.Result.Err == nil {
		return false
	}
	// A refusal shows in the step list too, with the check it ran.
	f := p.Failure()
	return f != nil && (f.In != inOperation || p.refusedBeforeOp())
}

// StartLabel is the Start button's words. After a refused switch the
// button names the world it starts, which is not the one the admin asked
// to switch to.
func (p ServerPage) StartLabel() i18n.Msg {
	if p.switchRefused() {
		return i18n.M("server.action.start_world", "world", p.World.Name)
	}
	return i18n.M("server.action.start")
}

// StartBlocked says why the last attempt to run the world did not, and what
// the admin can do, or is zero. It uses what Foreman already knows: the crash
// loop (SPEC 8.9) and the last start or restart the checks refused
// (SPEC 7.4). The page then offers a plain "Try to start again" for after
// the fix, in place of the main Start button; an admin must still be able
// to start by hand (SPEC 8.9).
func (p ServerPage) StartBlocked() i18n.Msg {
	if !p.CanStart() {
		return i18n.Msg{}
	}
	if p.Status.State == game.StateCrashLooping {
		return i18n.M("server.blocked.crash_loop", "world", p.World.Name)
	}
	if !p.startRefused() || p.OffersAnyway() {
		return i18n.Msg{}
	}
	// The last action was the update, so the line names it, and fixing the
	// world is the way to keep its new version; the box offers the rollback.
	if p.Result.Action == game.AuditUpdate {
		return i18n.M("server.blocked.update", "version", p.Result.Version)
	}
	return i18n.M("server.blocked.refused", "world", p.World.Name)
}

// startRefused reports whether the last result is the pre-start check
// holding the world back, so a Start now would be refused the same way: a
// start or restart it refused, or the check a restart or update ran after
// its stop or new version, which failed the action instead (SPEC 7.4). A
// refused update changed nothing, so it says nothing of a Start.
func (p ServerPage) startRefused() bool {
	if !p.HaveResult {
		return false
	}
	err := p.Result.Err
	switch p.Result.Action {
	case game.AuditStart, game.AuditRestart:
		return game.IsRefusal(err) || checkFailed(err)
	case game.AuditUpdate:
		return checkFailed(err)
	}
	return false
}

// checkFailed reports whether err is the pre-start check run after the
// action had changed something, which failed the action rather than
// refusing it (SPEC 7.4).
func checkFailed(err error) bool {
	_, ok := errors.AsType[*game.PrecheckError](err)
	return ok && !game.IsRefusal(err)
}

// OffersAnyway reports whether the last result's box offers to go ahead
// anyway; the box then leads alone, with no advice to fix the world first.
func (p ServerPage) OffersAnyway() bool {
	f := p.Failure()
	return f != nil && f.Anyway != nil
}

// blockedAnnouncement is read out with the page's results while a start is
// blocked, so a screen reader user learns why Start server is gone.
var blockedAnnouncement = i18n.M("server.blocked.announce")

// CrashLooping reports whether the crash box leads with the ways to
// recover, in place of a separate note (SPEC 8.9, 17.9).
func (p ServerPage) CrashLooping() bool { return p.Status.State == game.StateCrashLooping }

// CanSnapshot reports whether Take snapshot is offered: when no operation
// runs and the game is settled, so the snapshot is not refused (SPEC 6.10).
func (p ServerPage) CanSnapshot() bool {
	switch p.Status.State {
	case game.StateStopped, game.StateRunning, game.StateCrashLooping:
		return !p.Busy()
	}
	return false
}

// CancelStopPath is where Cancel stop posts while players are being warned,
// or "". It names the world being stopped: in a switch, the one switched
// from (SPEC 7.6).
func (p ServerPage) CancelStopPath() string {
	o := p.Status.Operation
	if o == nil || o.Done {
		return ""
	}
	if _, ok := o.CountdownEnds(); !ok {
		return ""
	}
	id := p.World.ID
	if o.Switch != nil {
		id = o.Switch.From
	}
	return worldURL(PathGameCancel, id)
}

// PlayerTable is the player list the page shows. Live is true when it is
// who is online now, so its rows may offer actions (DESIGN 8.12).
type PlayerTable struct {
	// Caption is the live count the heading band shows.
	Caption i18n.Msg
	Players []game.Player
	Live    bool
}

// PlayerTable returns who is online now, also while a stop warns players;
// when who is online cannot be read during the warning, who was online when
// it began (SPEC 7.6, 8.1). It is nil when there is nobody to list.
func (p ServerPage) PlayerTable() *PlayerTable {
	if p.PlayersKnown {
		if len(p.Players) == 0 {
			return nil
		}
		return &PlayerTable{Caption: i18n.M("server.players.caption", "count", len(p.Players)), Players: p.Players, Live: true}
	}
	o := p.Status.Operation
	if o == nil || o.Done || len(o.Players) == 0 || p.Status.State == game.StateUnknown {
		return nil
	}
	return &PlayerTable{Players: o.Players}
}

// Crashed reports whether the page shows the crash message.
func (p ServerPage) Crashed() bool {
	return p.Status.State == game.StateCrashed || p.Status.State == game.StateCrashLooping
}

// CrashLeads reports whether the crash is the newest thing the page reports,
// so its message comes first; otherwise it is marked as earlier.
func (p ServerPage) CrashLeads() bool {
	// A crash whose time is not known yet is the current state, so it leads.
	c := p.Status.LastCrash
	return p.Crashed() && (!p.HaveResult || c.IsZero() || p.Result.At.Before(c))
}

// opSuperseded reports whether the failed operation the status still holds
// is older than the last result, as when a later switch was refused before
// it began: its step list and note are then dropped.
func (p ServerPage) opSuperseded() bool {
	o := p.Status.Operation
	if o == nil || !o.Done || o.Error == "" || !p.HaveResult {
		return false
	}
	f := p.Failure()
	return f == nil || f.In != inOperation
}

func (p ServerPage) CanStop() bool {
	return !p.Busy() && game.IsRunning(p.Status.State)
}

func (p ServerPage) CanRestart() bool {
	return !p.Busy() && p.Status.State == game.StateRunning
}

// The plate's buttons keep their place across states (DESIGN 6, "Controls
// stay put"): Take snapshot leads in every state, then the state's own
// buttons. While a start, stop or restart is under way the buttons of the
// state it began in stay, disabled, so nothing moves until it settles.

// transition reports whether the server is between states.
func (p ServerPage) transition() bool {
	s := p.Status.State
	return p.Busy() || s == game.StateStarting || s == game.StateStopping
}

// runControls reports whether the state's own buttons are the running
// game's, Restart and Stop, rather than Start.
func (p ServerPage) runControls() bool {
	if p.Busy() {
		switch p.Status.Operation.Action {
		case game.AuditRestart, game.AuditStop:
			return true
		case game.AuditStart:
			return false
		}
	}
	switch p.Status.State {
	case game.StateRunning, game.StateStopping, game.StateCrashed:
		return true
	}
	return false
}

// ShowStart, ShowRestart and ShowStop say whether each button is drawn; a
// drawn button the state refuses is disabled.
func (p ServerPage) ShowStart() bool {
	if p.CanStart() {
		return true
	}
	switch p.Status.State {
	case game.StateStopped, game.StateCrashLooping, game.StateStarting:
		return p.transition() && !p.runControls()
	}
	return false
}

func (p ServerPage) ShowRestart() bool {
	return p.CanRestart() || (p.transition() && p.runControls() && p.Status.State != game.StateCrashed)
}

func (p ServerPage) ShowStop() bool {
	return p.CanStop() || (p.transition() && p.runControls())
}

// ShowSnapshot says whether Take snapshot is drawn: in every state the
// server can be seen in, disabled when refused. While Docker cannot be
// asked the page shows nothing it cannot know (SPEC 7.1).
func (p ServerPage) ShowSnapshot() bool { return p.Status.State != game.StateUnknown }

// SnapshotLeads is true while the game runs, through a stop or restart:
// Take snapshot is then the plate's primary (DESIGN 7.1).
func (p ServerPage) SnapshotLeads() bool {
	return p.runControls() && p.Status.State != game.StateCrashed
}

func (p ServerPage) CanForceStop() bool { return game.MayForceStop(p.Status.State) }

// ActionsNote explains the actions left out, or is zero.
func (p ServerPage) ActionsNote() i18n.Msg {
	switch {
	case p.Status.State == game.StateUnknown:
		return i18n.M("server.actions_note.unknown")
	case p.Busy() && p.Status.Operation.Action == game.AuditSwitch:
		return i18n.M("server.actions_note.switch")
	case p.Busy():
		return i18n.M("server.actions_note.busy")
	case p.Status.State == game.StateStarting || p.Status.State == game.StateStopping:
		return i18n.M("server.actions_note.unsettled")
	}
	return i18n.Msg{}
}

// ShowOperation reports whether the step list is shown: while the
// operation runs, and after it failed.
func (p ServerPage) ShowOperation() bool {
	return showOp(p.shownOp()) && !p.opSuperseded() && !p.cancelled()
}

// shownOp is the operation the step list shows: the controller's, or, for a
// start, restart, switch, update or mod change the checks refused before the controller
// began one, the check that refused it. Every refusal then lists what ran,
// with the refusal in it, through the same list (SPEC 7.3, 17.9).
func (p ServerPage) shownOp() *game.Operation {
	if !p.refusedBeforeOp() {
		return p.Status.Operation
	}
	o := &game.Operation{Action: p.Result.Action, Done: true, Error: p.Result.Err.Error(), Err: p.Result.Err,
		Version: p.Result.Version, Steps: []game.Step{{Name: game.StepCheck, State: game.StepFailed}}}
	if o.Action == game.AuditSwitch {
		o.Switch = &game.SwitchInfo{From: cmp.Or(p.Result.From, p.World.ID), To: p.Result.Target}
	}
	return o
}

// refusedBeforeOp reports whether the last result is a start, restart,
// switch, update or mod change the checks refused before the controller began an
// operation for it, so the status holds none. An operation running now
// shows instead.
func (p ServerPage) refusedBeforeOp() bool {
	if !p.HaveResult || p.Result.Err == nil || !game.IsRefusal(p.Result.Err) || p.Busy() {
		return false
	}
	switch p.Result.Action {
	case game.AuditStart, game.AuditRestart, game.AuditSwitch, game.AuditUpdate, game.AuditMods:
	default:
		return false
	}
	o := p.Status.Operation
	return o == nil || o.Error != p.Result.Err.Error()
}

// ShowDownload is ShowOperation for the image download.
func (p ServerPage) ShowDownload() bool { return showOp(p.Status.Download) }

func showOp(o *game.Operation) bool { return o != nil && (!o.Done || o.Error != "") }

// PortalUnchecked says the last start, restart or switch could not ask the
// mod portal, so it went ahead without knowing whether players can download
// the world's mods (SPEC 7.4).
func (p ServerPage) PortalUnchecked() bool {
	o := p.shownOp()
	// A failed or refused action has its own message to read first.
	return o != nil && o.PortalUnchecked && o.Error == "" && !p.opSuperseded() && !p.cancelled()
}

// OperationHeading names the operation in the step list.
func (p ServerPage) OperationHeading() i18n.Msg {
	o := p.shownOp()
	failed := o.Done && o.Error != ""
	f := p.Failure()
	refused := failed && f != nil && f.Refused && f.In == inOperation
	if failed && f != nil && f.Stopped && f.In == inOperation {
		return i18n.M("server.op.start_stopped")
	}
	if o.Action == game.AuditRestart && p.ScheduleCountdown() {
		return i18n.M("server.op.scheduled_restart")
	}
	if sw := o.Switch; o.Action == game.AuditSwitch && sw != nil {
		from, to := p.name(sw.From), p.name(sw.To)
		switch {
		case refused:
			return i18n.M("server.op.switch_named_refused", "from", from, "to", to)
		case failed:
			return i18n.M("server.op.switch_named_failed", "from", from, "to", to)
		}
		return i18n.M("server.op.switch_named", "from", from, "to", to)
	}
	a := serverActionOf(o.Action)
	switch {
	case refused:
		return a.refused
	case failed:
		return a.failed
	}
	return a.heading
}

// stepList is one step list and the failure that may sit in it.
type stepList struct {
	Page    ServerPage
	Op      *game.Operation
	Failure *Failure
	In      failureIn // the Failure.In value that puts the failure here
}

// OperationList and DownloadList are the two step lists the page shows.
func (p ServerPage) OperationList() stepList {
	return stepList{Page: p, Op: p.shownOp(), Failure: p.Failure(), In: inOperation}
}

func (p ServerPage) DownloadList() stepList {
	return stepList{Page: p, Op: p.Status.Download, Failure: p.Failure(), In: inDownload}
}

// Steps are the steps the list shows. After a refusal by the pre-start
// check the steps that never ran are left out, since nothing was tried.
// After a failure the steps after the failed one fold into Later.
func (l stepList) Steps() []game.Step {
	if !l.refused() {
		return l.Op.Steps[:len(l.Op.Steps)-len(l.Later())]
	}
	var out []game.Step
	for _, s := range l.Op.Steps {
		if s.State != game.StepSkipped {
			out = append(out, s)
		}
	}
	return out
}

// Later are the steps a failure left unrun, when there are two or more:
// they fold into one line, so the error and the controls after it stay
// close (DESIGN 7.6). While the operation runs, every step shows.
func (l stepList) Later() []game.Step {
	if !l.Op.Done || l.refused() {
		return nil
	}
	steps := l.Op.Steps
	i := slices.IndexFunc(steps, func(s game.Step) bool { return s.State == game.StepFailed })
	if i < 0 {
		return nil
	}
	later := steps[i+1:]
	if len(later) < 2 || slices.ContainsFunc(later, func(s game.Step) bool { return s.State != game.StepSkipped }) {
		return nil
	}
	return later
}

// Left says how long the countdown on a step has to run, or is zero.
func (l stepList) Left(s game.Step) i18n.Msg {
	if s.State != game.StepProgress || s.Until.IsZero() {
		return i18n.Msg{}
	}
	n := int(math.Ceil(s.Until.Sub(l.Page.Now).Seconds()))
	if n <= 0 {
		return i18n.M("server.step.ending_now")
	}
	return i18n.M("server.step.seconds_left", "count", n)
}

// LeftMillis is the countdown's time left in milliseconds by the server's
// clock, which the browser counts down from, so a device whose clock is
// wrong still shows the right time left (SPEC 7.6).
func (l stepList) LeftMillis(s game.Step) int64 {
	return max(s.Until.Sub(l.Page.Now).Milliseconds(), 0)
}

// StepName is a step's words.
func (stepList) StepName(s game.Step) i18n.Msg { return stepName(s.Name) }

// Since says how long a player has been online.
func (ServerPage) Since(d time.Duration) i18n.Msg { return durationText(d) }

// refused reports whether this list's failed step is a refusal by the
// pre-start check, not a fault.
func (l stepList) refused() bool {
	return l.Failure != nil && l.Failure.Refused && l.Failure.In == l.In
}

// stopped reports whether this list's failed step is the one a stop the
// admin asked for ended (SPEC 7.6).
func (l stepList) stopped() bool {
	return l.Failure != nil && l.Failure.Stopped && l.Failure.In == l.In
}

// StepWord is the word beside a step (DESIGN 7.6). A step the pre-start
// check refused reads "Refused", and one a stop ended "Stopped", since
// nothing went wrong.
func (l stepList) StepWord(s game.StepState) i18n.Msg {
	switch s {
	case game.StepDone:
		return i18n.M("server.step.done")
	case game.StepProgress:
		return i18n.M("server.step.progress")
	case game.StepFailed:
		if l.refused() {
			return i18n.M("server.step.refused")
		}
		if l.stopped() {
			return i18n.M("server.step.stopped")
		}
		return i18n.M("server.step.failed")
	case game.StepSkipped:
		return i18n.M("server.step.skipped")
	}
	return i18n.M("server.step.waiting")
}

// StepClass is the step word's modifier class, or "". A refusal that
// offers a choice is a warning, matching its message (DESIGN 7.3).
func (l stepList) StepClass(s game.StepState) string {
	if s == game.StepFailed && l.refused() && l.Failure.Anyway != nil {
		return "step-state--warning"
	}
	if s == game.StepFailed && l.stopped() {
		return ""
	}
	switch s {
	case game.StepDone, game.StepProgress, game.StepFailed:
		return "step-state--" + string(s)
	}
	return ""
}

// Failure is the last action's error, worded for the admin, with what the
// page can offer next.
type Failure struct {
	// Message may hold the game's own words, so it is shown with msgHTML.
	Message i18n.Msg
	// Problems are the pre-start check's findings (SPEC 7.4).
	Problems []i18n.Msg
	// Refused is true when the pre-start check refused the action.
	Refused bool
	// Stopped is true when a stop the admin asked for ended the start,
	// which is what they chose, so the message is a note (SPEC 7.6).
	Stopped bool
	// Anyway offers to go ahead past the problems, when every problem
	// allows it. The box is then the confirmation (SPEC 7.4, 17.5).
	Anyway *Anyway
	// Download offers to download the missing game image (SPEC 3.7).
	Download bool
	// Undo names the "Before restore" snapshot a failed restore took, and
	// UndoPath is where restoring it is confirmed.
	Undo, UndoPath string
	// UndoLabel names the snapshot Undo restores when it is not a "Before
	// restore" one.
	UndoLabel i18n.Msg
	// UndoButton, when set, is the Undo button's whole label, so an action
	// undone the same way after success and after failure reads the same.
	UndoButton i18n.Msg
	// UndoText, when set, is the sentence before the Undo button, matching
	// UndoButton.
	UndoText i18n.Msg
	// Fix is the main fix a refusal offers first, such as matching the
	// world's mods to its save (SPEC 9.8, 17.9), or nil.
	Fix *Offer
	// Next is a link that follows the message, or nil.
	Next *Offer
	// In says which step list holds the message, or "" for on its own.
	In failureIn
	// Earlier is when the action ended, set when a crash after it leads
	// the page.
	Earlier time.Time
}

// failureIn names the step list a failure is shown in.
type failureIn string

const (
	inOperation failureIn = "operation" // the action's own steps
	inDownload  failureIn = "download"  // the game image download's steps
)

// Word is the message's leading word. A refusal that offers a choice is a
// warning, not an error: going ahead is the admin's call (DESIGN 7.3).
func (f *Failure) Word() i18n.Msg {
	if f.Stopped {
		return i18n.M("common.label.note")
	}
	if f.Anyway != nil {
		return i18n.M("common.label.warning")
	}
	return i18n.M("common.error.label")
}

// Kind is the message's kind, matching Word.
func (f *Failure) Kind() string {
	if f.Stopped {
		return "note"
	}
	if f.Anyway != nil {
		return "warning"
	}
	return "error"
}

// changedLead says why a go-ahead anyway did not run: what the box showed
// was no longer true, so the admin must read it again (SPEC 7.4, 17.5).
var changedLead = i18n.M("server.precheck.changed")

// resultWorldID is the world the last action was for: a switch's target,
// else this page's world.
func (p ServerPage) resultWorldID() string {
	if p.Result.Action == game.AuditSwitch && p.Result.Target != "" {
		return p.Result.Target
	}
	return p.World.ID
}

// Failure returns the last action's error, or nil.
func (p ServerPage) Failure() *Failure {
	if !p.HaveResult || p.Result.Err == nil || p.cancelled() {
		return nil
	}
	err := p.Result.Err
	f := &Failure{Undo: p.Result.Undo}
	if f.Undo != "" {
		f.UndoPath = withReturn(restorePath(p.World.ID, f.Undo), PathServer)
	}
	if p.Result.Action == game.AuditMods {
		f.UndoLabel = i18n.M("worlds.snapshot.label.before_mods")
	}
	// An update that failed after setting the version is undone by its
	// rollback, which puts the old version back with the save (SPEC 10.4).
	if r := p.Rollback; r != nil && p.Result.Action == game.AuditUpdate {
		f.Undo, f.UndoPath, f.UndoLabel = r.Snapshot.Name, r.Path, i18n.M("worlds.snapshot.label.before_update")
		f.UndoButton = i18n.M("server.undo.update", "version", r.Version)
		f.UndoText = i18n.M("server.failure.undo_update_text", "label", f.UndoLabel, "version", r.Version)
	}
	if p.Crashed() && p.CrashLeads() {
		f.Earlier = p.Result.At
	}
	var pe *game.PrecheckError
	var de *game.ImageDownloadError
	switch {
	case errors.As(err, &pe):
		switching := p.Result.Action == game.AuditSwitch
		name := p.World.Name
		if switching {
			name = p.WorldNames[p.Result.Target]
		}
		lead := precheckLeadFor(pe.Check, switching, name)
		if p.Result.Action == game.AuditUpdate {
			lead = updatePrecheckLead(pe.Check, p.World.Name, p.Result.Version)
			// The check after the new version was set failed the start
			// that follows it, so the update itself is done (SPEC 10.3).
			if checkFailed(err) {
				lead = i18n.M("server.precheck.update_set", "world", p.World.Name, "version", p.Result.Version)
			}
		}
		f.setPrecheck(pe, lead, p.resultWorldID())
		if pe.Check.CanStartAnyway() {
			f.Anyway = p.anyway(pe.Check)
		}
	case errors.Is(err, world.ErrModsChanged):
		f.setMods(p.modFailure())
	case errors.As(err, &de) && p.Result.Action == game.AuditUpdate:
		f.Message, f.Next, f.Fix = updateDownloadFailure(de, p.World.ID, p.Result.Version)
	case errors.As(err, &de):
		if !de.NotFound {
			f.Message = downloadFailure(de, p.Result.Action == game.AuditSwitch)
			break
		}
		// The version to fix belongs to the world the image is for.
		f.Message, f.Next = noImageLead(de), &Offer{Path: worldPath(p.resultWorldID()), Label: i18n.M("server.download.no_image_advice")}
	case errors.Is(err, game.ErrImageMissing):
		// The download is for this page's world only: a switch whose new
		// world lacks its image must never offer the old world's.
		f.Message = i18n.M("server.error.image_missing")
		f.Download = p.Result.Action != game.AuditSwitch || p.Result.Target == p.World.ID
	case p.Result.Action == game.AuditMods:
		f.setMods(p.modFailure())
	case startNamesMod(err):
		f.Message = startFailureText(err, p.ResultMods)
	default:
		f.Message = failureText(err)
	}
	f.Refused = game.IsRefusal(err)
	f.Stopped = game.StopEndedStart(err)
	text := err.Error()
	// A forced stop that interrupted a switch says in the operation's own
	// error which world it stopped.
	if o := p.Status.Operation; errors.Is(err, game.ErrCancelled) && o != nil && o.Done && o.Error != "" {
		if o.Err != nil {
			f.Message = failureText(o.Err)
		}
		text = o.Error
	}
	switch {
	case p.refusedBeforeOp(), p.Status.Operation != nil && p.Status.Operation.Done && p.Status.Operation.Error == text:
		f.In = inOperation
	case p.Status.Download != nil && p.Status.Download.Done && p.Status.Download.Error == text:
		f.In = inDownload
	}
	return f
}

// modFailure is the last mod change's failure box, as the Mods tab draws it
// too; the account link returns here.
func (p ServerPage) modFailure() *Failure {
	return modFailure(p.Result, p.World.ID, p.World.Name, p.Status.State, PathServer, p.Admin, p.ResultMods)
}

// setMods takes a mod change's message, fix and next link from m, keeping
// this box's Undo.
func (f *Failure) setMods(m *Failure) { f.Message, f.Fix, f.Next = m.Message, m.Fix, m.Next }

// modFailure is the box of a mod change of world id, named name, that
// failed with res.Err: the message, the fix it offers, and a link back to
// the Mods tab when the mods changed under the plan. state is the game's
// state now, and back is where entering the account returns (SPEC 9.4,
// 17.9). The Undo is each page's own.
func modFailure(res actionResult, id, name string, state game.State, back string, admin bool, installed []world.InstalledMod) *Failure {
	f := &Failure{Refused: game.IsRefusal(res.Err)}
	f.Message, f.Fix = modsFailure(res.Err, res.Mods, name, state, back, admin, installed)
	if errors.Is(res.Err, world.ErrModsChanged) {
		f.Next = &Offer{Path: modsPath(id), Label: i18n.M("mods.changed.next")}
	}
	return f
}

// Anyway is the offer to start, restart or switch past the pre-start
// check's problems. It names every step and the snapshots taken first, so
// its button acts at once (SPEC 7.4, 17.5).
type Anyway struct {
	// Path is where the button posts; Verb is the button's words, Open
	// the words of the choice that shows it, and Offer says the choice is
	// there, for a screen reader.
	Path              string
	Verb, Open, Offer i18n.Msg
	// Switch is set for a switch; Restart for a restart of a running game;
	// Update for a game version update to Version.
	Switch, Restart, Update bool
	Version                 string
	// World is the world that loads the save. From is the world a switch
	// leaves, and FromID its id, which the form sends.
	World, From, FromID string
	// Running is true when the game runs now, so it is stopped first.
	Running bool
	// Countdown is the warning players get before the stop, in seconds.
	Countdown int
	// Seen fingerprints what the box shows, so a stale box is refused.
	Seen string
}

// anyway builds the offer for the last refused action.
func (p ServerPage) anyway(check world.PreCheck) *Anyway {
	a := &Anyway{
		Path: p.StartPath(), Verb: i18n.M("server.anyway.start"), Open: i18n.M("server.anyway.start_open"), Offer: i18n.M("server.anyway.start_offer"), World: p.World.Name,
		Countdown: p.StopSeconds,
		Running:   game.IsRunning(p.Status.State),
	}
	switch p.Result.Action {
	case game.AuditRestart:
		a.Path, a.Verb, a.Open, a.Offer, a.Restart = p.RestartPath(), i18n.M("server.anyway.restart"), i18n.M("server.anyway.restart_open"), i18n.M("server.anyway.restart_offer"), true
	case game.AuditSwitch:
		a.Path, a.Verb, a.Open, a.Offer, a.Switch = switchPath(p.Result.Target), i18n.M("server.anyway.switch"), i18n.M("server.anyway.switch_open"), i18n.M("server.anyway.switch_offer"), true
		a.World, a.From, a.FromID = p.name(p.Result.Target), p.World.Name, p.World.ID
	case game.AuditUpdate:
		// The refusal came from the start after the version was set, so
		// going ahead is a plain start anyway (SPEC 10.3, 7.4).
		if p.World.GameVersion != p.Result.Version {
			a.toUpdate(p.World.ID, p.Result.Version)
		}
	}
	a.Seen = game.AnywayFingerprint(check, a.Running)
	return a
}

// updateAnyway is the offer to update a world that is not active past the
// pre-start check, shown on the world's own page (SPEC 10.3, 7.4).
func updateAnyway(check world.PreCheck, sum world.Summary, version string, countdown int) *Anyway {
	a := &Anyway{World: sum.Name, Countdown: countdown}
	a.toUpdate(sum.ID, version)
	a.Seen = game.AnywayFingerprint(check, a.Running)
	return a
}

// toUpdate makes the offer an update of the world id to version.
func (a *Anyway) toUpdate(id, version string) {
	a.Path, a.Verb, a.Open, a.Offer, a.Update, a.Version = updatePath(id), i18n.M("server.anyway.update"), i18n.M("server.anyway.update_open"), i18n.M("server.anyway.update_offer"), true, version
}

// durationISO is d as an ISO 8601 duration in whole minutes, for datetime.
func durationISO(d time.Duration) string {
	m := int(d / time.Minute)
	return fmt.Sprintf("PT%dH%dM", m/60, m%60)
}

// PlayerLists is what a player row reads from the world's lists while the
// game runs (DESIGN 8.12): the admin list, and the whitelist when the game
// keeps it. A list that cannot be read offers no button that depends on it.
type PlayerLists struct {
	// Admins holds the admin list's names, lower-cased; AdminsKnown is
	// false when the list was not read or could not be. AdminsUnreadable
	// says it could not be, which the players panel says (SPEC 8.2, 8.3).
	Admins           map[string]bool
	AdminsKnown      bool
	AdminsUnreadable bool
	// WhitelistKept is true when the running game keeps the whitelist, so
	// the rows offer its buttons (DESIGN 8.13). Whitelisted holds
	// its names, lower-cased.
	WhitelistKept bool
	Whitelisted   map[string]bool
	// Banned holds the ban list's names, lower-cased, for the rows of
	// players who are not online; BansKnown is false when it was not read
	// or could not be, and BansUnreadable says it could not be.
	Banned         map[string]bool
	BansKnown      bool
	BansUnreadable bool
}

// PlayerRow is one row of the players table.
type PlayerRow struct {
	game.Player
	// Actions is true when the row offers the player actions: the game runs,
	// the list is who is online now, and the name passes the check of SPEC
	// 14.9. Foreman never escapes a name to act on it.
	Actions bool
	// Admin marks a name on the admin list; AdminKnown is false when the
	// list could not be read, so neither admin button shows.
	Admin, AdminKnown bool
	// Whitelist is true when the whitelist buttons show, Whitelisted
	// whether the name is on it.
	Whitelist, Whitelisted bool
	// AdminListUnreadable is true when the admin list could not be read, so
	// the panel's note says why Make admin is missing and the row's actions
	// are described by it (SPEC 17).
	AdminListUnreadable bool
	// World is the world's id, for the action paths.
	World string
}

// Rows are the table's players with what each row offers.
func (t PlayerTable) rows(p ServerPage) []PlayerRow {
	actions := t.Live && p.Status.State == game.StateRunning && p.FactsKnown()
	rows := make([]PlayerRow, 0, len(t.Players))
	for _, pl := range t.Players {
		key := strings.ToLower(pl.Name)
		r := PlayerRow{Player: pl, World: p.World.ID, AdminKnown: p.Lists.AdminsKnown, AdminListUnreadable: p.Lists.AdminsUnreadable, Admin: p.Lists.Admins[key]}
		// A name that held a secret is shown as the mask, which is no
		// player's name: acting on it would only add the mask to the game's
		// lists (SPEC 14.8).
		r.Actions = actions && pl.Name != game.Mask && gamesettings.ValidateAdminName(pl.Name) == nil
		r.Whitelist, r.Whitelisted = p.Lists.WhitelistKept, p.Lists.Whitelisted[key]
		rows = append(rows, r)
	}
	return rows
}

// AdminListUnreadable says the players panel's rows offer no Make admin or
// Remove admin because the admin list could not be read (SPEC 8.2, 8.3).
func (p ServerPage) AdminListUnreadable() bool {
	return p.Lists.AdminsUnreadable && (slices.ContainsFunc(p.PlayerRows(), func(r PlayerRow) bool { return r.Actions }) || p.offlineActs())
}

// PlayerRows are the rows of the table the page shows.
func (p ServerPage) PlayerRows() []PlayerRow {
	t := p.PlayerTable()
	if t == nil {
		return nil
	}
	return t.rows(p)
}

// PlayerPost is a player action that acts at once, posted from its row
// (DESIGN 8.12).
type PlayerPost struct {
	Path, Name, Return, ID string
	Word                   i18n.Msg
}

// AtOnce are the row's actions that act at once, in the design's order:
// the admin change, then the whitelist change. A list that could not be
// read offers neither of its two buttons.
func (r PlayerRow) AtOnce() []PlayerPost {
	var out []PlayerPost
	add := func(a game.PlayerAction, prefix string, word i18n.Msg) {
		out = append(out, PlayerPost{Path: playerPath(r.World, string(a)), Name: r.Name, Return: PathServer, ID: prefix + r.Name, Word: word})
	}
	switch {
	case !r.AdminKnown:
	case r.Admin:
		add(game.PlayerDemote, idPlayerDemote, i18n.M("server.players.demote"))
	default:
		add(game.PlayerPromote, idPlayerPromote, i18n.M("server.players.promote"))
	}
	switch {
	case !r.Whitelist:
	case r.Whitelisted:
		add(game.PlayerWhitelistRemove, idPlayerWLRemove, i18n.M("server.players.whitelist_remove"))
	default:
		add(game.PlayerWhitelistAdd, idPlayerWLAdd, i18n.M("server.players.whitelist_add"))
	}
	return out
}

// KickPath and BanPath are the confirmations for this player, which return
// to the Server page.
func (r PlayerRow) KickPath() string { return r.confirmPath(game.PlayerKick) }
func (r PlayerRow) BanPath() string  { return r.confirmPath(game.PlayerBan) }

func (r PlayerRow) confirmPath(a game.PlayerAction) string {
	q := url.Values{"name": {r.Name}, returnField: {PathServer}}
	return playerPath(r.World, string(a)) + "?" + q.Encode()
}

// PlayerDone is the player action result to show as Done, or nil.
func (p ServerPage) PlayerDone() *PlayerResult {
	if p.PlayerResult == nil || !p.PlayerResult.Error.IsZero() {
		return nil
	}
	return p.PlayerResult
}

// PlayerFailed is the player action result to show as an error, or nil.
func (p ServerPage) PlayerFailed() *PlayerResult {
	if p.PlayerResult == nil || p.PlayerResult.Error.IsZero() {
		return nil
	}
	return p.PlayerResult
}

// PlayerReturn is the way back every player action from this page names.
func (ServerPage) PlayerReturn() string { return PathServer }

// readPlayerLists reads the lists the player rows need while the game runs
// (DESIGN 8.12). Each is read from the world's own files, which the game
// writes itself while it runs (SPEC 8.3).
func (s *server) readPlayerLists(ctx context.Context, id string) PlayerLists {
	var l PlayerLists
	l.Admins, l.AdminsKnown = s.readNameList(id, world.ServerAdminListFile, gamesettings.ParseAdminList)
	l.AdminsUnreadable = !l.AdminsKnown
	l.Banned, l.BansKnown = s.readBanNames(id)
	l.BansUnreadable = !l.BansKnown
	kept, err := s.game.WhitelistKept(ctx, id)
	if err != nil {
		s.log.Warn("read whitelist switch of the running game", "world", id, "error", err)
	}
	if kept {
		// A whitelist that cannot be read offers no whitelist button: which
		// of the two to offer is not known.
		l.Whitelisted, l.WhitelistKept = s.readNameList(id, world.ServerWhiteListFile, gamesettings.ParseWhitelist)
	}
	return l
}

// readNameList reads one of the world's name lists, lower-cased; a missing
// file is an empty list. It reports false when the file cannot be read.
func (s *server) readNameList(id, file string, parse func([]byte) ([]string, error)) (map[string]bool, bool) {
	read, err := s.worlds.ReadConfig(id, file)
	if err != nil {
		s.log.Warn("read player list", "world", id, "file", file, "error", err)
		return nil, false
	}
	names := map[string]bool{}
	if !read.Found {
		return names, true
	}
	list, err := parse(read.Data)
	if err != nil {
		s.log.Warn("read player list", "world", id, "file", file, "error", err)
		return nil, false
	}
	for _, n := range list {
		names[strings.ToLower(n)] = true
	}
	return names, true
}

// scheduleState is where the restart schedule stands, or zero when Foreman
// runs without one.
func (s *server) scheduleState() schedule.State {
	if s.scheduler == nil {
		return schedule.State{}
	}
	return s.scheduler.State()
}

// scheduleChanged is closed at the schedule's next change; nil, which never
// fires, without a schedule.
func (s *server) scheduleChanged() <-chan struct{} {
	if s.scheduler == nil {
		return nil
	}
	return s.scheduler.Changed()
}

// ShowNextRestart reports whether the "Next restart" fact shows: while the
// schedule is on and the game runs, since a stopped game is never restarted
// (DESIGN 8.15).
func (p ServerPage) ShowNextRestart() bool {
	return !p.Schedule.Next.IsZero() && p.Status.State == game.StateRunning && p.FactsKnown()
}

// NextRestartUTC is the next restart's text before time.js puts it in the
// viewer's zone.
func (p ServerPage) NextRestartUTC() string {
	return p.Schedule.Next.UTC().Format(notify.TimeLayout)
}

// scheduleHere reports whether the schedule's wait, countdown or skip is
// about this page's world.
func (p ServerPage) scheduleHere(ph schedule.Phase) bool {
	return p.Schedule.Phase == ph && p.Schedule.WorldID == p.World.ID
}

// ScheduleWaiting reports whether a scheduled restart waits for nobody to
// be online (DESIGN 8.15).
func (p ServerPage) ScheduleWaiting() bool { return p.scheduleHere(schedule.PhaseWaiting) }

// ScheduleCountdown reports whether the restart running now is the
// schedule's, so its step list is headed "Scheduled restart".
func (p ServerPage) ScheduleCountdown() bool {
	o := p.Status.Operation
	return p.scheduleHere(schedule.PhaseCountdown) && o.Running() && o.Action == game.AuditRestart
}

// ScheduleWait is the waiting note's sentences.
func (p ServerPage) ScheduleWait() i18n.Msg {
	msg := i18n.M("server.schedule.waiting", "time", momentUTC(p.Schedule.Until))
	if p.Schedule.Joined != "" {
		// The name is the game's, shown as written and marked English, as
		// chat and console lines are (SPEC 22.3).
		msg = join(msg, i18n.M("server.schedule.joined", "name", i18n.Game(p.Schedule.Joined)))
	}
	if p.Schedule.Unasked {
		msg = join(msg, i18n.M("server.schedule.unasked"))
	}
	return msg
}

// ScheduleSkipped says today's scheduled restart was skipped, and why, or
// is zero. It stays until another operation or a newer result takes the
// card (DESIGN 8.15).
func (p ServerPage) ScheduleSkipped() i18n.Msg {
	st := p.Schedule
	if !p.scheduleHere(schedule.PhaseSkipped) || p.Busy() || (p.HaveResult && p.Result.At.After(st.SkippedAt)) {
		return i18n.Msg{}
	}
	at := momentUTC(st.SkippedAt)
	var msg i18n.Msg
	switch st.Reason {
	case schedule.SkipAdmin:
		msg = i18n.M("server.schedule.skipped_admin", "time", at)
	case schedule.SkipMissed:
		msg = i18n.M("server.schedule.skipped_missed", "time", at)
	default:
		msg = i18n.M("server.schedule.skipped_players", "time", at)
	}
	if !st.Next.IsZero() {
		msg = join(msg, i18n.M("server.schedule.next_is", "time", momentUTC(st.Next)))
	}
	return msg
}

// ShowLowDisk reports whether the low-disk warning shows: while the game
// runs and the disk holding Foreman's data is low (SPEC 8.13, DESIGN 8.17).
func (p ServerPage) ShowLowDisk() bool {
	return p.Status.LowDisk && game.IsRunning(p.Status.State)
}

// LowDisk is the low-disk warning's sentence. The reserve comes from the
// code, never from the string.
func (p ServerPage) LowDisk() i18n.Msg {
	return i18n.M("server.disk.low", "free", i18n.Size(p.Status.FreeBytes), "reserve", i18n.Size(world.SpaceReserve))
}

// ShowLANUnpublished reports whether the LAN warning shows: while the game
// runs in a VPN sidecar's network and the sidecar published no host port for
// UDP 34197 (SPEC 4.13). It never blocks a start, and a published port is
// no proof that LAN players can reach it.
func (p ServerPage) ShowLANUnpublished() bool {
	return p.Status.LANUnpublished != "" && game.IsRunning(p.Status.State)
}

// LANUnpublished is the LAN warning's sentence. The name is Docker's name
// for the sidecar the game joined.
func (p ServerPage) LANUnpublished() i18n.Msg {
	return i18n.M("server.lan.unpublished", "sidecar", p.Status.LANUnpublished)
}

// SnapshotsAllPath is the all-worlds Snapshots page, where the low-disk
// warning's next step is.
func (ServerPage) SnapshotsAllPath() string { return PathSnapshots }

// A player's ids are a prefix and the name. Each prefix begins no other
// prefix and no fixed id on the page, so no name can make one id into
// another: a player called "done" never takes #player-done, nor "row-alice"
// alice's row (DESIGN 8.12). A name that passed the check has no spaces.
const (
	idPlayerRow      = "pr-"
	idPlayerDetails  = "pd-"
	idPlayerSummary  = "ps-"
	idPlayerPromote  = "pa-promote-"
	idPlayerDemote   = "pa-demote-"
	idPlayerWLAdd    = "pa-wl-add-"
	idPlayerWLRemove = "pa-wl-remove-"
	idPlayerKick     = "pa-kick-"
	idPlayerBan      = "pa-ban-"
)

// playerIDPrefixes are all of them, for the test that keeps them apart.
var playerIDPrefixes = []string{idPlayerRow, idPlayerDetails, idPlayerSummary, idPlayerPromote, idPlayerDemote, idPlayerWLAdd, idPlayerWLRemove, idPlayerKick, idPlayerBan}

// The row's own ids.
func (r PlayerRow) RowID() string     { return idPlayerRow + r.Name }
func (r PlayerRow) DetailsID() string { return idPlayerDetails + r.Name }
func (r PlayerRow) SummaryID() string { return idPlayerSummary + r.Name }
func (r PlayerRow) KickID() string    { return idPlayerKick + r.Name }
func (r PlayerRow) BanID() string     { return idPlayerBan + r.Name }
