package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// A world's own pages hang off PathWorld.
const (
	PathWorld          = "/worlds/{id}"
	PathWorldRename    = "/worlds/{id}/rename"
	PathWorldArchive   = "/worlds/{id}/archive"
	PathWorldUnarchive = "/worlds/{id}/unarchive"
	PathWorldDelete    = "/worlds/{id}/delete"
	PathDeleted        = "/deleted"
)

// WorldsPage is the world list (SPEC 5.4, DESIGN 8.2).
type WorldsPage struct {
	Worlds []world.Summary
	// Archived are the archived worlds, shown in a closed foldout at the
	// foot of the list (SPEC 5.9).
	Archived []world.Summary
	// Deleted names the world a delete just removed, for the message, and
	// DeletedKept says whether its final snapshot remains under Deleted
	// worlds.
	Deleted     string
	DeletedKept bool
	// Unarchived is the world an Unarchive on the list just unarchived.
	Unarchived *world.Summary
	// Busy says what runs on a world, by world id, for the worlds a running
	// operation is busy on. Switchable marks the worlds that get a Switch
	// button. SwitchWait is set when a world has no button only because an
	// operation is running.
	Busy       map[string]i18n.Msg
	Switchable map[string]bool
	SwitchWait bool
	// SnapshotAdds is the space each world's snapshots add, by world id
	// (SPEC 6.6); a world with none has no entry. AddsUnknown is set when
	// the count failed, and the list then says "unknown".
	SnapshotAdds map[string]uint64
	AddsUnknown  bool
	// ActiveState is the game's state, shown beside the active world when
	// HaveState (DESIGN 8.2).
	ActiveState game.State
	HaveState   bool
	// Continue is where each Unfinished world's set-up goes on, by world id
	// (SPEC 5.6). Ready marks the worlds whose map settings are saved: their
	// set-up is done and the first start makes the map.
	Continue map[string]string
	Ready    map[string]bool
}

// WorldFacts is one world's row of facts, with what its snapshots add (SPEC 6.6).
type WorldFacts struct {
	world.Summary
	Adds        uint64
	AddsUnknown bool
}

// Facts gathers a world's facts for the list's rows.
func (p WorldsPage) Facts(w world.Summary) WorldFacts {
	return WorldFacts{Summary: w, Adds: p.SnapshotAdds[w.ID], AddsUnknown: p.AddsUnknown}
}

// StateWord is the active world's state badge word (DESIGN 7.5).
func (p WorldsPage) StateWord() i18n.Msg { return stateWord(p.ActiveState) }

// SwitchPath is where a world's Switch button goes.
func (WorldsPage) SwitchPath(id string) string { return switchPath(id) }

// SavesPath and UnarchivePath are an archived row's two actions (SPEC 5.9).
// Unarchive comes back to the list.
func (WorldsPage) SavesPath(id string) string { return savesPath(id) }
func (WorldsPage) UnarchivePath(id string) string {
	return withReturn(unarchivePath(id), PathWorlds)
}

// LiveState is the server's state beside the active world's name on each
// of its pages (DESIGN 7.5). Have is false for any other world.
type LiveState struct {
	State game.State
	Have  bool
	// Name is the active world's name, set only for the status strip
	// over every page (DESIGN 6); empty elsewhere.
	Name string
}

// Word is the state badge's word.
func (l LiveState) Word() i18n.Msg { return stateWord(l.State) }

// liveState reads the server's state for the active world.
func (s *server) liveState(id string, active bool) LiveState {
	if !active {
		return LiveState{}
	}
	return LiveState{State: s.game.Status(id).State, Have: true}
}

func (WorldsPage) templateName() string { return "worlds" }

func (WorldsPage) navItem() string { return PathWorlds + navPage }

// worldURL is a world route's pattern with id in place of {id}, so each
// world URL is built from the pattern its handler is registered on.
// TestWorldURLsRouteToTheirPatterns routes each builder's URL back.
func worldURL(pattern, id string) string { return strings.Replace(pattern, "{id}", id, 1) }

func worldPath(id string) string { return worldURL(PathWorld, id) }

func savesPath(id string) string { return worldURL(patternSaves, id) }

func unarchivePath(id string) string { return worldURL(PathWorldUnarchive, id) }

// WorldTabs are the links between a world's pages; Current is the one shown
// ("overview", "saves", "snapshots" or "settings"), and Settings is false for
// a world whose settings cannot be read (DESIGN 6, "Sub-navigation").
type WorldTabs struct {
	Path, Current string
	Settings      bool
	// Under marks Current as the section the page belongs to, not the page
	// itself (aria-current "true", not "page"; DESIGN 6).
	Under bool
	// Sub are the current page's own sub-pages, listed under it.
	Sub []SubTab
}

func worldTabs(w world.Summary, current string) WorldTabs {
	return WorldTabs{Path: worldPath(w.ID), Current: current, Settings: !w.Newer && !w.Unreadable}
}

// settingsTabs are a world's pages from the settings pages. under is true
// on a page reached from Settings rather than Settings itself.
func settingsTabs(id string, under bool) WorldTabs {
	return WorldTabs{Path: worldPath(id), Current: "settings", Settings: true, Under: under}
}

func deletePath(id string) string { return worldURL(PathWorldDelete, id) }

func (s *server) worldRoutes() {
	s.mux.HandleFunc("GET "+PathWorlds, s.requireUser(s.handleWorlds))
	s.mux.HandleFunc("GET "+PathWorld, s.requireUser(s.handleWorld))
	s.mux.HandleFunc("POST "+PathWorldRename, s.requireUser(s.handleRename))
	s.mux.HandleFunc("POST "+PathWorldArchive, s.requireUser(s.handleArchive))
	s.mux.HandleFunc("POST "+PathWorldUnarchive, s.requireUser(s.handleUnarchive))
	s.mux.HandleFunc("GET "+PathWorldDelete, s.requireUser(s.handleDeleteForm))
	s.mux.HandleFunc("POST "+PathWorldDelete, s.requireUser(s.handleDelete))
	s.deletedRoutes()
	s.mux.HandleFunc("GET "+PathImport, s.requireUser(s.handleImportForm))
	s.handleLong("POST "+PathImportFolder, s.requireUser(s.handleImportFolder))
	s.handleUpload("POST "+PathImportUpload, withFraming(s.saveUploadLimit), s.requireUser(s.guardUpload(s.handleImportUpload)))
}

// WorldPage is one world's page (SPEC 5.4, 5.8; DESIGN 8.2).
type WorldPage struct {
	// Restored says a restore begun here was done (restoredToast).
	Restored []Toast
	World    world.Summary
	// ContinuePath is where an Unfinished world's set-up goes on (SPEC 5.6).
	ContinuePath string
	// Ready says the world's map settings are saved, so its set-up is done
	// and the first start makes the map; SetupPath reopens step 4 (SPEC 5.6).
	Ready     bool
	SetupPath string
	// SetupDone says the page follows step 4's Finish, so the Ready note is
	// its Done box.
	SetupDone bool
	// Name refills the rename field.
	Name      string
	NameError i18n.Msg
	// ArchiveError says why an archive or unarchive was refused.
	ArchiveError i18n.Msg
	// CanSwitch offers "Switch to this world": the world is not the active
	// one (SPEC 7.9). SwitchBusy says an
	// operation stops it, with a link to the Server page (DESIGN 7.1).
	CanSwitch  bool
	SwitchBusy bool
	// MissingImage is the game image this host lacks for the world, asked
	// of the local Docker only when it is offered for a switch (SPEC 3.7).
	MissingImage string
	// Busy says what runs on this world now, so both worlds of a switch
	// show it (SPEC 7.9); it is zero when nothing does.
	Busy i18n.Msg
	// Done is the message after a rename or an import; Warning follows an
	// import whose version could not be checked; SpaceAgeWarning follows an
	// upload whose Space Age choice differs from the save's (SPEC 5.5).
	Done            i18n.Msg
	Warning         i18n.Msg
	SpaceAgeWarning i18n.Msg
	// ImportSync, after an import, offers to match the mods to the save.
	ImportSync string
	// Download is "running" or "failed" while the world's last game image
	// download is so, else "" (SPEC 3.7).
	Download string
	// Rollback, when set, offers going back to the version before the last
	// update (SPEC 10.4); ReleasesPath loads the release notice (SPEC 10.2).
	Rollback     *RollbackOffer
	ReleasesPath string
	// UpdateDone and UpdateFailure say how the last update of a world that
	// is not active ended, since the Server page shows only the active
	// world's (SPEC 10.3). At most one is set, and only on the page the
	// update sent the admin to, which takes focus and reads it out
	// (DESIGN 7.6).
	UpdateDone    i18n.Msg
	UpdateFailure *Failure
	// ServerLink offers the Server page beside the busy note, which shows
	// the operation only for the active world or a switch.
	ServerLink bool
	// Working says an action or the image download runs on the world, so
	// the page reloads the block that shows what it does and how it ended.
	Working bool
	// FollowDownload says only the image download runs, so the block's
	// reload says so and its end is swapped in place; DownloadEnded is what
	// that reload reads out (SPEC 16.3, 17.9).
	FollowDownload bool
	DownloadEnded  i18n.Msg
	// The favorite form (SPEC 5.12): CanFavorite shows it, FavName refills
	// its name, FavDefaultMap says the favorite will get the default map,
	// and FavMade confirms one just made.
	CanFavorite   bool
	FavName       string
	FavError      i18n.Msg
	FavDefaultMap bool
	FavMade       *FavoriteMade
	// Exchange is the map exchange string to copy, or why there is none
	// (SPEC 5.6); nil for a world this Foreman cannot read.
	Exchange *ExchangeField
	// Players is the players of the save the world loads (SPEC 8.14); nil
	// when this page has none to show.
	Players *SavePlayersPanel
}

func (WorldPage) templateName() string { return "world" }
func (WorldPage) navItem() string      { return PathWorlds }

func (p WorldPage) hasErrors() bool { return !p.NameError.IsZero() || !p.FavError.IsZero() }

// ImportPath and GeneratePath are where the world list's import and generate
// links go.
func (WorldsPage) ImportPath() string   { return PathImport }
func (WorldsPage) GeneratePath() string { return PathGenerate }

// FavoritesPath is the favorites list, shown beside Generate and Import.
func (WorldsPage) FavoritesPath() string { return PathFavorites }

// Problems lists the rename field's error.
func (p WorldPage) Problems() []Problem { return problems(Problem{"name", p.NameError}) }

// MaxName and MaxFavoriteName are the longest names the rename and favorite
// fields allow (SPEC 5.8).
func (WorldPage) MaxName() int         { return world.MaxWorldName }
func (WorldPage) MaxFavoriteName() int { return world.MaxFavoriteName }

// Paths the world page links and posts to.
func (p WorldPage) WorldPath() string     { return worldPath(p.World.ID) }
func (p WorldPage) RenamePath() string    { return worldURL(PathWorldRename, p.World.ID) }
func (p WorldPage) ArchivePath() string   { return worldURL(PathWorldArchive, p.World.ID) }
func (p WorldPage) UnarchivePath() string { return unarchivePath(p.World.ID) }
func (p WorldPage) SnapshotsPath() string { return snapshotsPath(p.World.ID) }
func (p WorldPage) DeletePath() string    { return deletePath(p.World.ID) }
func (p WorldPage) SwitchPath() string    { return switchPath(p.World.ID) }
func (p WorldPage) Tabs() WorldTabs       { return worldTabs(p.World, "overview") }

// DeleteRefusal says why the world cannot be deleted, or is zero when it can.
func (p WorldPage) DeleteRefusal() i18n.Msg { return deleteRefusal(p.World, p.Busy) }

// DeleteWaitsOnServer reports whether the delete refusal is a running
// operation, which the Server page follows (SPEC 17.9).
func (p WorldPage) DeleteWaitsOnServer() bool {
	return !p.Busy.IsZero() && !p.World.Active && !p.World.Newer && !p.World.Unreadable
}

// deleteRefusal says, in words, why a world cannot be deleted, so the page
// can show that instead of a button that would be refused (DESIGN 7.1).
// busy is what runs on the world now, or zero.
func deleteRefusal(w world.Summary, busy i18n.Msg) i18n.Msg {
	switch {
	case w.Active:
		return i18n.M("worlds.delete.refusal.active")
	case w.Newer:
		return i18n.M("worlds.delete.refusal.newer")
	case w.Unreadable:
		return i18n.M("worlds.delete.refusal.unreadable")
	case !busy.IsZero():
		return i18n.M("worlds.delete.refusal.busy", "busy", busy)
	}
	return i18n.Msg{}
}

// busyText says what the running operation is doing to a world, or returns
// the zero Msg when none runs. name words a world's id for a sentence.
func busyText(op *game.Operation, name func(id string) string) i18n.Msg {
	if op == nil || op.Done {
		return i18n.Msg{}
	}
	sw := op.Switch
	if sw == nil {
		return i18n.M("worlds.busy.operation", "action", serverActionOf(op.Action).busy)
	}
	from, to := name(sw.From), name(sw.To)
	for _, st := range op.Steps {
		if st.State == game.StepProgress {
			return i18n.M("worlds.busy.switch_step", "from", from, "to", to, "step", stepName(st.Name))
		}
	}
	return i18n.M("worlds.busy.switch", "from", from, "to", to)
}

// worldBusy says what runs on the world now, or the zero Msg. Only a switch
// reads world names, and only its two.
func (s *server) worldBusy(id string) i18n.Msg {
	return busyText(s.game.Status(id).Operation, s.worldName)
}

// busyByID is worldBusy for Foreman's own sentences in an MCP or REST
// answer, which name a switch's worlds by id (SPEC 14.12).
func (s *server) busyByID(id string) i18n.Msg {
	return busyText(s.game.Status(id).Operation, worldInProse)
}

// deleteBusy says what runs on the world by worldWork's rule, or is zero:
// the busy state the Delete page, delete_world's preview and the delete
// itself all refuse by (SPEC 5.10). An action of the web layer alone, such
// as an import, holds no world lock and would store its result under the
// id after dropWorldState (SPEC 5.2), so it is named too. name words a
// switch's worlds: s.worldName for a page, worldInProse for an MCP answer.
func (s *server) deleteBusy(id string, name func(id string) string) i18n.Msg {
	work := s.worldWork(id)
	if !work.working() {
		return i18n.Msg{}
	}
	if busy := busyText(work.op, name); !busy.IsZero() {
		return busy
	}
	return i18n.M("worlds.busy.operation", "action", otherAction.busy)
}

// worldWork is what runs on one world, read once for its page: the web
// layer's actions and their last result, then the operation server control
// has on it (SPEC 7.2, 17.9).
type worldWork struct {
	run   runState
	op    *game.Operation
	state game.State
}

// worldWork reads the world's actions before its status, so a page with an
// action's result never also reloads itself away from it.
func (s *server) worldWork(id string) worldWork {
	run := s.runs.state(id)
	st := s.game.Status(id)
	return worldWork{run: run, op: st.Operation, state: st.State}
}

// running reports whether server control has an operation running.
func (w worldWork) running() bool { return opRuns(w.op) }

// working reports whether anything runs on the world, so its page reloads
// its activity block until it ends.
func (w worldWork) working() bool { return w.running() || w.run.Running }

func opRuns(op *game.Operation) bool { return op != nil && !op.Done }

// handleWorlds shows the world list (SPEC 5.4).
func (s *server) handleWorlds(w http.ResponseWriter, r *http.Request, u store.User) {
	list, err := s.worlds.List(r.Context())
	if err != nil {
		s.fail(w, r, "list worlds", err)
		return
	}
	p := WorldsPage{}
	for _, w := range list {
		if w.Archived {
			p.Archived = append(p.Archived, w)
		} else {
			p.Worlds = append(p.Worlds, w)
		}
	}
	// Each world's status is read once for the page.
	statuses := make(map[string]game.Status, len(list))
	for _, w := range list {
		statuses[w.ID] = s.game.Status(w.ID)
		if w.Active {
			p.ActiveState, p.HaveState = statuses[w.ID].State, true
		}
	}
	s.markSwitching(&p, statuses)
	s.markSnapshotAdds(&p)
	for _, w := range p.Worlds {
		if !w.Unfinished {
			continue
		}
		if setupReady(w, s.mapSettingsSaved(r.Context(), w.ID)) {
			if p.Ready == nil {
				p.Ready = map[string]bool{}
			}
			p.Ready[w.ID] = true
			continue
		}
		if p.Continue == nil {
			p.Continue = map[string]string{}
		}
		p.Continue[w.ID] = s.continuePath(r.Context(), w)
	}
	if id := r.URL.Query().Get(unarchivedQuery); id != "" {
		if i := slices.IndexFunc(p.Worlds, func(w world.Summary) bool { return w.ID == id }); i >= 0 {
			p.Unarchived = &p.Worlds[i]
		}
	}
	if id := r.URL.Query().Get("deleted"); world.ValidID(id) {
		p.Deleted, p.DeletedKept, err = s.deletedWorld(id, list)
		if err != nil {
			s.fail(w, r, "list deleted worlds", err)
			return
		}
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// markSnapshotAdds fills in each world's "Snapshots add" figure from one
// counting pass, the same one the Snapshots pages use, so the figures agree.
// A failed count is logged once and the list still shows.
func (s *server) markSnapshotAdds(p *WorldsPage) {
	if len(p.Worlds) == 0 {
		return
	}
	count, err := s.worlds.CountSnapshots()
	if err != nil {
		s.log.Error("count snapshots", "error", err)
		p.AddsUnknown = true
		return
	}
	p.SnapshotAdds = count.WorldAdds()
}

// markSwitching fills in what the list shows about switching: a Switch
// button on each world that can be switched to, and what runs on the worlds
// an operation is busy on. While one runs on the active world or the row's
// world, the button is left off and the page says why, as switchBusy does
// for one world.
// statuses are the worlds' statuses.
func (s *server) markSwitching(p *WorldsPage, statuses map[string]game.Status) {
	p.Busy = map[string]i18n.Msg{}
	p.Switchable = map[string]bool{}
	activeBusy := false
	for _, w := range p.Worlds {
		if text := busyText(statuses[w.ID].Operation, s.worldName); !text.IsZero() {
			p.Busy[w.ID] = text
			activeBusy = activeBusy || w.Active
		}
	}
	for _, w := range p.Worlds {
		switch {
		case w.Active || w.Unreadable || w.Newer:
		case activeBusy || !p.Busy[w.ID].IsZero():
			p.SwitchWait = true
		default:
			p.Switchable[w.ID] = true
		}
	}
}

// deletedWorld names the world a delete just removed, for the message on
// the list, and says whether it kept snapshots. A world that kept none is
// named by its id. The name is empty while the world exists, so a crafted
// link cannot claim a live world was deleted.
func (s *server) deletedWorld(id string, live []world.Summary) (name string, kept bool, err error) {
	for _, w := range live {
		if w.ID == id {
			return "", false, nil
		}
	}
	gone, err := s.worlds.Deleted()
	if err != nil {
		return "", false, err
	}
	for _, d := range gone {
		if d.ID == id {
			return d.Name, true, nil
		}
	}
	return id, false, nil
}

// findWorld returns the world with the path's id, or answers the request
// itself with 404 or 500.
func (s *server) findWorld(w http.ResponseWriter, r *http.Request, u store.User) (world.Summary, bool) {
	sum, err := s.worlds.Get(r.Context(), r.PathValue("id"))
	if err == nil {
		return sum, true
	}
	s.notFoundOrFail(w, r, u, "read world", err)
	return world.Summary{}, false
}

func (s *server) handleWorld(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	// The result and whether an action runs are read together, so a page
	// that follows the update shows its result or waits for it, never
	// neither.
	work := s.worldWork(sum.ID)
	var done i18n.Msg
	var failure *Failure
	if followsOwnAction(r) {
		done, failure = s.updateOutcome(r.Context(), sum, work.run)
	}
	p := s.worldPageWith(r.Context(), sum, sum.Name, i18n.Msg{}, work)
	p.UpdateDone, p.UpdateFailure = done, failure
	if !activityPoll(r) { // the activity block's reload needs no list
		s.fillSavePlayers(r.Context(), &p)
	}
	p.SetupDone = p.Ready && r.URL.Query().Get(setupDoneQuery) != ""
	p.Done = renameDone(r.URL.Query().Get("renamed"), sum.Name)
	if p.Done.IsZero() {
		p.Done = archiveDone(r.URL.Query().Get("archived"), sum)
	}
	s.importFacts(&p, r)
	s.clonedFacts(&p, r)
	s.favoriteFacts(&p, r)
	p.Restored = s.restoredToast(r)
	// The page reloads its activity block while an action or the world's
	// image download runs; when it has ended, it reloads whole, so the
	// version, the rollback offer and the download note are current
	// (SPEC 16.3).
	// A download runs as an action of its own; no operation runs beside it.
	downloading := p.Download == "running"
	p.FollowDownload = downloading && !work.running()
	p.Working = p.Working || downloading
	if activityPoll(r) && !p.Working {
		// When only the download was followed, nothing else on the page
		// changed: the block is swapped in place and its end read out, so
		// text typed elsewhere and focus stay (SPEC 17.9).
		if r.URL.Query().Get(followQuery) == followDownload {
			p.DownloadEnded = downloadEnded(p)
		} else {
			w.Header().Set("HX-Refresh", "true")
		}
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// followQuery marks the activity block's reload as following only the
// world's image download; followDownload is its value.
const (
	followQuery    = "follow"
	followDownload = "download"
)

// downloadEnded is what the page reads out when the image download it
// followed has ended.
func downloadEnded(p WorldPage) i18n.Msg {
	if p.Download == "failed" {
		return i18n.M("worlds.world.download_failed", "version", p.World.GameVersion)
	}
	return i18n.M("worlds.world.download_done", "version", p.World.GameVersion)
}

// renameDone is the message after a rename. The link carries the new name,
// and the message shows only while that is still the world's name, so a
// crafted link cannot put words on the page.
func renameDone(renamed, current string) i18n.Msg {
	if renamed == "" || renamed != current {
		return i18n.Msg{}
	}
	return i18n.M("worlds.world.renamed", "name", current)
}

// archiveDone is the message after an archive or unarchive. The link says
// which, and the message shows only while the world is in that state, so a
// crafted link cannot put words on the page.
func archiveDone(change string, sum world.Summary) i18n.Msg {
	switch {
	case change == archiveOn && sum.Archived:
		return i18n.M("worlds.world.archive.done", "name", sum.Name)
	case change == archiveOff && !sum.Archived:
		return i18n.M("worlds.world.unarchive.done", "name", sum.Name)
	}
	return i18n.Msg{}
}

// worldPage builds a world's page, with its Switch panel's state. A world
// this Foreman cannot start gets no panel, because the page already says
// why above.
func (s *server) worldPage(ctx context.Context, sum world.Summary, name string, nameError i18n.Msg) WorldPage {
	return s.worldPageWith(ctx, sum, name, nameError, s.worldWork(sum.ID))
}

// worldPageWith is worldPage with what runs on the world already read.
func (s *server) worldPageWith(ctx context.Context, sum world.Summary, name string, nameError i18n.Msg, work worldWork) WorldPage {
	p := WorldPage{World: sum, Name: name, NameError: nameError}
	if sum.Unfinished {
		p.Ready = setupReady(sum, s.mapSettingsSaved(ctx, sum.ID))
		switch {
		case sum.Archived:
		case p.Ready:
			p.SetupPath = newMapPath(sum.ID)
		default:
			p.ContinuePath = s.continuePath(ctx, sum)
		}
	}
	if op := work.op; work.running() {
		p.Busy = busyText(op, s.worldName)
		p.ServerLink = sum.Active || op.Switch != nil
		if !p.ServerLink && op.Action == game.AuditUpdate && op.Version != "" {
			p.Busy = i18n.M("worlds.world.updating", "version", op.Version)
		}
	}
	p.Working = work.working()
	if !sum.Unreadable && !sum.Newer {
		ex := s.worldExchange(ctx, sum)
		p.Exchange = &ex
	}
	if !sum.Unreadable && !sum.Newer {
		p.ReleasesPath = releasesPath(sum.ID)
		p.Rollback = s.rollbackOffer(sum.ID, worldPath(sum.ID))
	}
	switch {
	case sum.Unreadable || sum.Newer || sum.Active || sum.Archived:
	case work.running():
		// Busy already says what runs on this world.
	case s.activeBusy(ctx):
		p.SwitchBusy = true
	default:
		p.CanSwitch = true
		if ref, present, err := s.game.ImageFor(ctx, sum.ID); err == nil && !present {
			p.MissingImage = ref
		}
	}
	return p
}

// handleRename changes a world's display name only (SPEC 5.8). It is not a
// risky operation, so it takes no snapshot (SPEC 6.2).
func (s *server) handleRename(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	name := r.PostFormValue("name")
	err := s.worlds.Rename(r.Context(), sum.ID, name)
	if err == nil {
		// An open Server page of the world shows the new name (SPEC 16.3).
		s.runs.worldEdited(sum.ID)
		http.Redirect(w, r, worldPath(sum.ID)+"?renamed="+url.QueryEscape(strings.TrimSpace(name)), http.StatusSeeOther)
		return
	}
	status, msg, ok := s.refusal(w, r, u, "rename world", err)
	if !ok {
		return
	}
	p := s.worldPage(r.Context(), sum, name, msg)
	s.favoriteFacts(&p, r)
	s.page(w, r, status, u.Username, p)
}

// The audit actions of archive and unarchive (SPEC 12.9), and the values the
// redirect's "archived" query carries.
const (
	AuditWorldArchive   = "world-archive"
	AuditWorldUnarchive = "world-unarchive"
	archiveOn           = "on"
	archiveOff          = "off"
	// unarchivedQuery names the world an Unarchive on another page unarchived.
	unarchivedQuery = "unarchived"
)

// archiveWorld archives or unarchives a world and records it under by
// (SPEC 5.9, 12.9). The page and the MCP tools both use it, so each is
// refused for the same reasons. Nothing is deleted, so the record is
// written after the change, as for the other settings, and only when
// something changed.
func (s *server) archiveWorld(ctx context.Context, by game.Actor, id string, on bool) error {
	changed, err := s.worlds.SetArchived(ctx, id, on)
	if err != nil || !changed {
		return err
	}
	action := AuditWorldUnarchive
	if on {
		action = AuditWorldArchive
	}
	s.audit(ctx, by, action, id, "")
	return nil
}

func (s *server) handleArchive(w http.ResponseWriter, r *http.Request, u store.User) {
	s.changeArchive(w, r, u, true)
}

func (s *server) handleUnarchive(w http.ResponseWriter, r *http.Request, u store.User) {
	s.changeArchive(w, r, u, false)
}

// changeArchive archives or unarchives the world in the path and comes back
// to its page. A refusal shows the page again with the reason.
func (s *server) changeArchive(w http.ResponseWriter, r *http.Request, u store.User, on bool) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	err := s.archiveWorld(r.Context(), actor(u), sum.ID, on)
	if ret := returnOf(r); err == nil && !on && ret != "" {
		http.Redirect(w, r, withResult(ret, []string{unarchivedQuery}, url.Values{unarchivedQuery: {sum.ID}}), http.StatusSeeOther)
		return
	}
	if err == nil {
		change := archiveOff
		if on {
			change = archiveOn
		}
		http.Redirect(w, r, worldPath(sum.ID)+"?archived="+change, http.StatusSeeOther)
		return
	}
	status, msg, ok := s.refusal(w, r, u, "archive world", err)
	if !ok {
		return
	}
	p := s.worldPage(r.Context(), sum, sum.Name, i18n.Msg{})
	p.ArchiveError = msg
	s.favoriteFacts(&p, r)
	s.page(w, r, status, u.Username, p)
}

// DeletePage confirms deleting a world (SPEC 5.10, DESIGN 7.4).
type DeletePage struct {
	World world.Summary
	// ConfirmName refills the typed name after a mistake.
	ConfirmName string
	NameError   i18n.Msg
	// Error says why the delete was refused, in plain words.
	Error i18n.Msg
	// Busy says what runs on the world now; it makes the page a refusal.
	Busy i18n.Msg
}

// Will is the confirm page's list of what the delete does, which the
// delete_world preview gives too (SPEC 5.10, 21.8).
func (p DeletePage) Will() []i18n.Msg {
	label, folder, size := i18n.M("worlds.snapshot.label.before_delete"), i18n.Code("worlds/"+p.World.ID), i18n.Size(p.World.DiskBytes)
	if p.World.SizeUnknown {
		return []i18n.Msg{i18n.M("worlds.delete.final_unknown", "label", label), i18n.M("worlds.delete.folder_unknown", "folder", folder), i18n.M("worlds.delete.keeps")}
	}
	return []i18n.Msg{i18n.M("worlds.delete.final", "label", label, "size", size), i18n.M("worlds.delete.folder", "folder", folder, "size", size), i18n.M("worlds.delete.keeps")}
}

func (DeletePage) templateName() string { return "delete" }
func (DeletePage) navItem() string      { return PathWorlds }

func (p DeletePage) hasErrors() bool { return !p.NameError.IsZero() || !p.Error.IsZero() }

// Problems lists the name field's error for the summary.
func (p DeletePage) Problems() []Problem {
	return problems(Problem{"confirm-name", p.NameError})
}

// Refusal says why the world cannot be deleted, or is zero when it can.
func (p DeletePage) Refusal() i18n.Msg { return deleteRefusal(p.World, p.Busy) }

// Path is where the confirmation posts.
func (p DeletePage) Path() string { return deletePath(p.World.ID) }

// WorldPath is where cancelling goes.
func (p DeletePage) WorldPath() string { return worldPath(p.World.ID) }

// Tabs are the world's pages; Delete is reached from Overview (DESIGN 6).
func (p DeletePage) Tabs() WorldTabs {
	t := worldTabs(p.World, "overview")
	t.Under = true
	return t
}

func (s *server) handleDeleteForm(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, DeletePage{World: sum, Busy: s.deleteBusy(sum.ID, s.worldName)})
}

// handleDelete deletes a world after its final snapshot (SPEC 5.10). A
// refusal shows the confirmation page again with the reason.
func (s *server) handleDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	p := DeletePage{
		World:       sum,
		ConfirmName: r.PostFormValue("confirm_name"),
		Busy:        s.deleteBusy(sum.ID, s.worldName),
	}
	err := s.deleteWorld(r.Context(), actor(u), sum, p.ConfirmName)
	if err == nil {
		http.Redirect(w, r, PathWorlds+"?deleted="+sum.ID, http.StatusSeeOther)
		return
	}
	if errors.Is(err, world.ErrWrongName) {
		p.NameError = i18n.M("worlds.delete.wrong_name", "name", sum.Name)
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	status, msg, ok := s.refusal(w, r, u, "delete world", err)
	if !ok {
		return
	}
	p.Error = msg
	s.page(w, r, status, u.Username, p)
}

// deleteDetail is world-delete's detail. The record is written before the
// delete, which can still fail, so it says the delete was requested. Every
// delete takes a final snapshot (SPEC 5.10).
func deleteDetail(name string) string {
	return fmt.Sprintf("%s: requested; final snapshot: yes", name)
}

// AuditWorldDelete is the audit action of a world's delete (SPEC 12.9).
const AuditWorldDelete = "world-delete"

// deleteWorld deletes a world as its Delete page does (SPEC 5.10). The
// refusals come first, so a refused delete leaves no record; then world-delete is recorded,
// and the delete is refused when the record cannot be written (SPEC 12.9).
// typedName is the name typed to confirm; MCP passes the world's own.
func (s *server) deleteWorld(ctx context.Context, by game.Actor, sum world.Summary, typedName string) error {
	switch {
	case sum.Newer:
		return world.ErrNewerFormat
	case sum.Unreadable:
		return world.ErrUnreadable
	case sum.Active:
		return world.ErrActive
	case typedName != sum.Name:
		return world.ErrWrongName
	case !s.deleteBusy(sum.ID, s.worldName).IsZero():
		return world.ErrBusy
	}
	// A world another operation holds is refused before the record is
	// written. Delete takes the lock again; an operation that starts in
	// between still makes Delete refuse, after the record.
	unlock, err := s.worlds.Lock(sum.ID)
	if err != nil {
		return err
	}
	unlock()
	if err := s.addAudit(ctx, by, AuditWorldDelete, sum.ID, deleteDetail(sum.Name)); err != nil {
		return fmt.Errorf("record the delete in the audit log: %w", err)
	}
	if err := s.worlds.Delete(ctx, sum.ID, typedName, by.Username); err != nil {
		return err
	}
	// No factory map outlives its world (SPEC 5.16).
	if err := s.game.ForgetFactoryMap(sum.ID); err != nil {
		s.log.Warn("remove the factory map of a deleted world", "world", sum.ID, "error", err)
	}
	s.dropWorldState(sum.ID)
	// A deleted world's unfinished mod plan goes with it (SPEC 3.4).
	if err := s.store.ClearModPlan(ctx, sum.ID); err != nil {
		s.log.Warn("clear the mod plan of a deleted world", "world", sum.ID, "error", err)
	}
	// An open Server page of the world finds it gone and loads again.
	s.runs.snapshotsChanged()
	return nil
}

// dropWorldState drops what the controller and the web layer keep in memory by
// a deleted world's id: a world made later may get the same id (SPEC 5.2),
// and must show none of it. deleteWorld refuses while an action runs, so
// none stores a result after this. The count of edits stays, as an open
// stream of the world still reads it.
func (s *server) dropWorldState(id string) {
	s.game.ForgetWorld(id)
	s.runs.forget(id)
	s.console.forget(id)
	s.playerResults.forget(id)
	if s.marks != nil {
		s.marks.forget(id)
	}
}

// rollbackOffer returns the rollback a page offers, or nil when there is
// none (SPEC 10.4); ret is the page, which the rollback returns to.
func (s *server) rollbackOffer(id, ret string) *RollbackOffer {
	snap, version, err := s.worlds.RollbackTarget(id)
	if err != nil {
		if !errors.Is(err, world.ErrNoRollback) {
			s.log.Error("find the rollback snapshot", "world", id, "error", err)
		}
		return nil
	}
	return &RollbackOffer{Snapshot: snap, Version: version, Path: withReturn(rollbackPath(id), ret)}
}
