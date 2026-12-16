package web

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Server control routes (SPEC 7). Each action posts to the world it acts on.
const (
	PathServer      = "/"
	PathGameStart   = "/worlds/{id}/start"
	PathGameStop    = "/worlds/{id}/stop"
	PathGameRestart = "/worlds/{id}/restart"
	PathGameForce   = "/worlds/{id}/force-stop"
	PathGameSwitch  = "/worlds/{id}/switch"
	PathGamePull    = "/worlds/{id}/pull-image"
	PathGameEvents  = "/worlds/{id}/events"
	// PathStripEvents streams the status strip to signed-in pages that
	// have no stream of their own (SPEC 16.3, DESIGN 6 Shell).
	PathStripEvents = "/state/events"
	// PathGameCancel ends the stop countdown on the world whose game is
	// stopping; in a switch that is the world switched from (SPEC 7.6).
	PathGameCancel   = "/worlds/{id}/cancel-stop"
	PathGameSnapshot = "/worlds/{id}/take-snapshot"
	// PathGameDismiss closes the Done box of the world's last action
	// (SPEC 17.9).
	PathGameDismiss = "/worlds/{id}/dismiss-result"
)

// The stop countdown field (SPEC 7.6): whole seconds from 0 to the
// controller's limit; left empty it is the app setting, 60 until changed.
var (
	maxCountdownSeconds     = int(game.MaxStopCountdown / time.Second)
	defaultCountdownSeconds = int(game.StopCountdown / time.Second)
)

// Live updates (SPEC 16.3). heartbeatEvery keeps a quiet stream inside the
// idle limit and is when the stream checks that its user is still signed
// in. playersLimit bounds the RCON call behind the player list.
var (
	heartbeatEvery = 25 * time.Second
	playersLimit   = 2 * time.Second
)

// gameRuns holds the server control actions that run past their request,
// their last results, and the live pages watching them.
type gameRuns struct {
	ctx       context.Context // ends at Close; actions run in it, and live pages end with it
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	mu        sync.Mutex
	closed    bool
	running   map[string]int                  // actions in flight, by world id
	locking   map[string]int                  // those of them that hold the world's lock
	results   map[string]actionResult         // by world id
	asides    map[string][]actionResult       // actions asked for while another ran
	cancelled map[string]bool                 // worlds whose running action had its stop cancelled
	toasted   map[string]map[string]toastMark // by world id, the result toasts a page has shown, by key (DESIGN 6)
	toastSeq  uint64                          // counts page loads and marks; see toastMark
	followed  map[uint64]bool                 // page loads a switch's reload went on from, each honoured once
	edited    map[string]uint64               // by world id, counts changes to the world's own record outside an action, such as a rename
	detached  map[string][]string             // by world id, the MCP tools' detached work running on it (mcpDetached)
	changed   chan struct{}                   // closed and replaced when a result is stored, or when a snapshot is taken or deleted outside a task
	closeOnce sync.Once
}

// actionResult is how the last action on a world ended.
type actionResult struct {
	Action string
	Err    error
	// Restored and Undo name the snapshot a restore put back and the
	// "Before restore" snapshot it took first.
	Restored string
	Undo     string
	// Target is the world a switch was asked to go to, and From the world
	// it left.
	Target, From string
	// Taken is the label of the snapshot a Server page snapshot took, as
	// snapshotLabelArg gives it.
	Taken any
	// Version is the game version an update was asked to go to.
	Version string
	// Mods is what a mod change's result keeps from its plan.
	Mods modResult
	// At is when the action ended.
	At time.Time
	// Op is the operation a cancelled stop countdown ended, which names its
	// toast both before and after the result is stored (SPEC 7.6).
	Op uint64
}

func newGameRuns() *gameRuns {
	g := &gameRuns{running: map[string]int{}, locking: map[string]int{}, results: map[string]actionResult{},
		asides: map[string][]actionResult{}, cancelled: map[string]bool{}, toasted: map[string]map[string]toastMark{}, followed: map[uint64]bool{}, edited: map[string]uint64{}, changed: make(chan struct{})}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	return g
}

// close ends the live pages and interrupts the actions still running, and
// waits for both. The game itself is never stopped (SPEC 3.8).
func (g *gameRuns) close() {
	g.closeOnce.Do(func() {
		g.mu.Lock()
		g.closed = true
		g.mu.Unlock()
		g.cancel()
		g.wg.Wait()
	})
}

// track counts f as in flight, or reports false once close has begun.
func (g *gameRuns) track() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trackLocked()
}

func (g *gameRuns) trackLocked() bool {
	if g.closed {
		return false
	}
	g.wg.Add(1)
	return true
}

// runOn starts an action in the background on every world in ids; a switch
// holds two, and each world's page shows its result. holdsLock is true for
// every action that takes the world's lock and false for an image
// download. When no lock-holding action runs on a world, a new one forgets
// the world's last results, so the page shows only what it does. A
// lock-holding action asked for while another runs keeps its result apart,
// so it never hides the first one's. A download never takes the main place
// from a lock-holding action.
func (g *gameRuns) runOn(ids []string, holdsLock bool, do func(ctx context.Context) actionResult) bool {
	g.mu.Lock()
	if !g.trackLocked() {
		g.mu.Unlock()
		return false
	}
	other := make([]bool, len(ids))
	for i, id := range ids {
		other[i] = holdsLock && g.locking[id] > 0
		if holdsLock && !other[i] || !holdsLock && g.running[id] == 0 {
			delete(g.results, id)
			delete(g.asides, id)
			delete(g.toasted, id)
			g.changedLocked()
		}
		g.running[id]++
		if holdsLock {
			g.locking[id]++
		}
	}
	g.mu.Unlock()
	go func() {
		defer g.wg.Done()
		res := do(g.ctx)
		res.At = time.Now()
		g.mu.Lock()
		defer g.mu.Unlock()
		for i, id := range ids {
			if g.running[id]--; g.running[id] == 0 {
				delete(g.running, id)
				delete(g.cancelled, id)
			}
			if holdsLock {
				if g.locking[id]--; g.locking[id] == 0 {
					delete(g.locking, id)
				}
			} else {
				_, has := g.results[id]
				other[i] = g.locking[id] > 0 || has
			}
			if other[i] {
				g.asides[id] = append(g.asides[id], res)
			} else {
				g.results[id] = res
			}
		}
		g.changedLocked()
	}()
	return true
}

// markCancelled notes that the action running on a world is having its stop
// countdown cancelled, so its result is on the way. It does nothing when no
// action runs, since the result is then stored already.
func (g *gameRuns) markCancelled(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[id] > 0 {
		g.cancelled[id] = true
	}
}

// unmarkCancelled undoes markCancelled for a cancel that did not happen.
func (g *gameRuns) unmarkCancelled(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.cancelled, id)
}

// cancelPending reports whether a cancelled action's result has not been
// stored yet. It ends with the actions on the world, so a later snapshot or
// download never revives the message (SPEC 7.6).
func (g *gameRuns) cancelPending(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cancelled[id]
}

func (g *gameRuns) changedLocked() {
	close(g.changed)
	g.changed = make(chan struct{})
}

// inFlight reports whether an action is running on the world. It is true
// from the request until the result is stored, which spans the moments
// before and after the controller's operation shows in its status.
func (g *gameRuns) inFlight(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running[id] > 0
}

// runState is one view of a world's actions, read under one lock.
type runState struct {
	Result  actionResult
	Ended   bool // Result holds the world's last result
	Running bool // an action runs on the world
}

// state reads the world's result and whether an action runs on it at one
// moment. An action stores its result as it stops running, and a new one
// forgets the old result as it starts, so a page built from two separate
// reads can see neither a result nor a running action, and then neither
// shows the result nor waits for it (SPEC 9.13, 10.3, 17.9).
func (g *gameRuns) state(id string) runState {
	g.mu.Lock()
	defer g.mu.Unlock()
	res, ok := g.results[id]
	return runState{Result: res, Ended: ok, Running: g.running[id] > 0}
}

// forget drops a deleted world's results, asides, cancel and toast marks.
func (g *gameRuns) forget(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.results, id)
	delete(g.asides, id)
	delete(g.cancelled, id)
	delete(g.toasted, id)
}

func (g *gameRuns) result(id string) (actionResult, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	res, ok := g.results[id]
	return res, ok
}

// closable reports whether the person may close the result's box: a success
// or a cancelled stop. A failure stays until the next action (SPEC 17.9).
func (r actionResult) closable() bool {
	return r.Err == nil || errors.Is(r.Err, game.ErrStopCancelled)
}

// dismiss forgets the world's last result when it is the one that ended at
// the given time and may be closed. A newer result, a failure, or none is
// left alone; the asides and the running actions are never touched.
func (g *gameRuns) dismiss(id string, at int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	res, ok := g.results[id]
	if !ok || !res.closable() || res.At.UnixNano() != at {
		return
	}
	delete(g.results, id)
	g.changedLocked()
}

// toastMark says when a result toast was first shown and by which page,
// both as counts of toastSeq: a page load takes a new count, which names the
// page and dates its marks, and each mark a stream makes takes one too
// (DESIGN 6, "Toasts").
type toastMark struct{ At, Page uint64 }

// byPage reports whether a page load made the mark: a stream's mark takes a
// count after its page's.
func (m toastMark) byPage() bool { return m.At == m.Page }

// shownByPage is marks less those only a stream made.
func shownByPage(marks map[string]toastMark) map[string]toastMark {
	out := make(map[string]toastMark, len(marks))
	for k, m := range marks {
		if m.byPage() {
			out[k] = m
		}
	}
	return out
}

// marksOf is the marks the page load named page made, by itself or by its
// stream.
func marksOf(marks map[string]toastMark, page uint64) map[string]toastMark {
	out := map[string]toastMark{}
	for k, m := range marks {
		if m.Page == page {
			out[k] = m
		}
	}
	return out
}

// movedParam names the page load a Server page after a switch goes on from:
// the page's own before live.js reloads it, or one the switch's redirect
// takes for the admin's next page. The result toasts drop it, with
// ownResultQuery.
const movedParam = "moved"

// movedFrom is the page load that r, a reload after a switch, goes on from.
// Each is honoured once and must name a load already made, so a reload of
// the same address, or a made-up one, is an ordinary load.
func (g *gameRuns) movedFrom(r *http.Request) (uint64, bool) {
	page, err := strconv.ParseUint(r.URL.Query().Get(movedParam), 10, 64)
	if err != nil || page == 0 {
		return 0, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if page >= g.toastSeq || g.followed[page] {
		return 0, false
	}
	g.followed[page] = true
	return page, true
}

// loadToasts names a page load before it reads the world's results and
// marks: a mark made after this count, even one made while the load is
// drawn, is one the load may not have seen, so its stream sends it
// (liveStream.newToasts; DESIGN 6, "Toasts").
func (g *gameRuns) loadToasts() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.toastSeq++
	return g.toastSeq
}

// pageToasts notes that the page load named page (loadToasts) showed the
// world's result toasts with these keys, so a later load leaves them out.
// The results stay, with their Undo and Switch back offers; the next action
// forgets the marks with them. A key only a stream had sent is marked again
// as this load's.
func (g *gameRuns) pageToasts(id string, page uint64, keys []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, k := range keys {
		if m, ok := g.toasted[id][k]; ok && !m.byPage() {
			delete(g.toasted[id], k)
		}
	}
	g.markLocked(id, keys, page, page)
}

// streamToasts notes that the stream of the page named page sent the
// world's result toasts with these keys.
func (g *gameRuns) streamToasts(id string, keys []string, page uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.toastSeq++
	g.markLocked(id, keys, g.toastSeq, page)
}

func (g *gameRuns) markLocked(id string, keys []string, at, page uint64) {
	if g.toasted[id] == nil {
		g.toasted[id] = map[string]toastMark{}
	}
	for _, k := range keys {
		if _, ok := g.toasted[id][k]; !ok {
			g.toasted[id][k] = toastMark{At: at, Page: page}
		}
	}
}

// toastedKeys returns the world's toast marks.
func (g *gameRuns) toastedKeys(id string) map[string]toastMark {
	g.mu.Lock()
	defer g.mu.Unlock()
	return maps.Clone(g.toasted[id])
}

// others returns the results of the actions asked for while another ran.
func (g *gameRuns) others(id string) []actionResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]actionResult(nil), g.asides[id]...)
}

func (g *gameRuns) watch() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.changed
}

func actor(u store.User) game.Actor { return game.Actor{UserID: u.ID, Username: u.Username} }

// home is where setup and sign-in land: the Server page.
func (s *server) home() string { return PathServer }

func (s *server) gameRoutes() {
	s.mux.HandleFunc("GET /{$}", s.requireUser(s.handleServer))
	s.mux.HandleFunc("POST "+PathGameStart, s.requireUser(s.handleStart))
	s.mux.HandleFunc("GET "+PathGameStop, s.requireUser(s.handleStopForm))
	s.mux.HandleFunc("POST "+PathGameStop, s.requireUser(s.handleStop))
	s.mux.HandleFunc("GET "+PathGameRestart, s.requireUser(s.handleStopForm))
	s.mux.HandleFunc("POST "+PathGameRestart, s.requireUser(s.handleStop))
	s.mux.HandleFunc("GET "+PathGameForce, s.requireUser(s.handleForceStopForm))
	s.mux.HandleFunc("POST "+PathGameForce, s.requireUser(s.handleForceStop))
	s.mux.HandleFunc("POST "+PathGamePull, s.requireUser(s.handlePull))
	s.mux.HandleFunc("POST "+PathGameCancel, s.requireUser(s.handleCancelStop))
	s.mux.HandleFunc("POST "+PathGameSnapshot, s.requireUser(s.handleServerSnapshot))
	s.mux.HandleFunc("POST "+PathGameDismiss, s.requireUser(s.handleDismissResult))
	s.switchRoutes()
	s.handleLong("GET "+PathGameEvents, s.requireUser(s.handleEvents))
	s.handleLong("GET "+PathStripEvents, s.requireUser(s.handleStripEvents))
}

// activeWorld returns the active world; found is false when none is, or
// when its folder is gone (SPEC 7). It reads that world alone, so another
// world's folder never slows or fails it (SPEC 16).
func (s *server) activeWorld(ctx context.Context) (world.Summary, bool, error) {
	id, found, err := s.store.ActiveWorld(ctx)
	if err != nil || !found {
		return world.Summary{}, false, err
	}
	sum, err := s.worlds.Get(ctx, id)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, world.ErrNotFolder) {
		return world.Summary{}, false, nil
	}
	if err != nil {
		return world.Summary{}, false, err
	}
	// Get reads the active id again; a switch that ends in between leaves
	// sum.Active false, and then this world is no longer the active one.
	return sum, sum.Active, nil
}

// serverPage builds the server page for a world from its status, asking
// the game who is online when it is running.
func (s *server) serverPage(ctx context.Context, sum world.Summary, st game.Status) ServerPage {
	p := ServerPage{World: sum, HasWorld: true, Status: st, Now: s.now(), JoinAddress: s.joinAddress(), StopSeconds: s.stopSeconds(ctx)}
	p.Result, p.HaveResult = s.runs.result(sum.ID)
	if p.HaveResult && st.Operation.Running() {
		// A result is stored only after its operation ended, so a status read
		// before that, which still shows it running, is stale (SPEC 17.7): read it
		// again, or the page would say Done with no way back.
		st = s.game.Status(sum.ID)
		p.Status = st
	}
	if !p.HaveResult && s.runs.cancelPending(sum.ID) {
		p.Result, p.HaveResult = cancelledByOperation(st, s.now())
	}
	p.Others = s.runs.others(sum.ID)
	p.Toasted = s.runs.toastedKeys(sum.ID)
	if p.HaveResult && p.Result.Action == game.AuditMods {
		p.Result.Mods.Titles = s.worlds.InstalledTitles(sum.ID)
		p.Ready = p.Result.Err == nil && s.ready(ctx, sum)
	}
	p.ModsNotice = s.planner != nil
	p.LoadsNext = s.loadsNext(sum.ID)
	s.switchNames(&p)
	// An update sets the version only after its "Before update" snapshot, so
	// one that failed with the version set has a rollback too (SPEC 10.3).
	if p.HaveResult && p.Result.Action == game.AuditUpdate && (p.Result.Err == nil || p.Result.Version == sum.GameVersion && !game.IsRefusal(p.Result.Err)) {
		p.Rollback = s.rollbackOffer(sum.ID, PathServer)
	}
	if st.State == game.StateCrashLooping {
		p.StartAnywaySnap = s.startAnywaySnapshot(sum.ID)
	}
	// The mods are read only while the crash or a failed start names a mod,
	// which is rare, rather than for every page (SPEC 8.7).
	if namesMod(st.Crash) {
		p.CrashMods = s.installedMods(sum.ID)
	}
	if p.HaveResult && startNamesMod(p.Result.Err) {
		p.ResultMods = s.installedMods(p.resultWorldID())
	}
	// Said before Start is pressed (SPEC 3.7). Only local Docker is asked;
	// when it cannot answer, Start finds out and says so.
	if p.CanStart() {
		if ref, present, err := s.game.ImageFor(ctx, sum.ID); err == nil {
			p.Image, p.ImageMissing = ref, !present
		}
	}
	// While a stop warns players the game still runs, and the list shows
	// who joins or leaves meanwhile (SPEC 7.6).
	_, warning := st.Operation.CountdownEnds()
	if st.State == game.StateRunning || warning {
		ctx, cancel := context.WithTimeout(ctx, playersLimit)
		defer cancel()
		players, err := s.game.Players(ctx, sum.ID)
		p.Players, p.PlayersKnown, p.PlayersError = players, err == nil, err != nil
		if len(p.Players) > 0 {
			p.Lists = s.readPlayerLists(ctx, sum.ID)
		}
	}
	p.Schedule = s.scheduleState()
	// The play time and the count of the save's players (SPEC 8.15). The view
	// never waits for a read, whose result arrives as UpdateSavePlayers; when
	// it cannot be had the page shows nothing rather than a guess.
	if v, err := s.game.SavePlayers(ctx, sum.ID); err == nil {
		p.SavePlayers, p.HaveSavePlayers = v, true
	}
	s.offlinePlayerLists(ctx, sum, &p)
	// The time of drawing, after the reads above, which may take up to
	// playersLimit: the countdown's time left is measured from it, so it
	// is never sent too long (SPEC 7.6).
	p.Now = s.now()
	return p
}

// joinAddress is the host:port players join, or "" when the operator set
// none: Foreman never guesses it (SPEC 3.2).
func (s *server) joinAddress() string {
	if s.cfg == nil {
		return ""
	}
	return s.cfg.PublicAddress
}

// startAnywaySnapshot returns a world's newest snapshot when it is a
// "Before start anyway" one, which a crash loop offers to restore
// (SPEC 17.9), or nil. With a newer snapshot the world has moved on, and
// the restore would undo more than the start.
func (s *server) startAnywaySnapshot(id string) *world.Snapshot {
	list, err := s.worlds.Snapshots(id)
	if err != nil {
		s.log.Error("list snapshots", "world", id, "error", err)
		return nil
	}
	if len(list) == 0 || list[0].Reason != game.ReasonStartAnyway {
		return nil
	}
	return &list[0]
}

func (s *server) handleServer(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, found, err := s.activeWorld(r.Context())
	if err != nil {
		s.fail(w, r, "find the active world", err)
		return
	}
	if !found {
		s.page(w, r, http.StatusOK, u.Username, ServerPage{})
		return
	}
	// The load is named before it reads anything, so a toast marked while it
	// is drawn still comes by its stream (DESIGN 6, "Toasts").
	seq := s.runs.loadToasts()
	p := s.serverPage(r.Context(), sum, s.game.Status(sum.ID))
	p.Admin = isAdmin(u)
	p.PlayerResult = s.playerResults.take(u.ID, sum.ID, PathServer)
	p.RecentSnapshots, p.RecentFailed = s.recentSnapshots(sum.ID)
	p.Restored = s.restoredToast(r)
	p.ScheduleDone = s.scheduleSkipDone(r)
	// The load after the admin's own action shows its toasts even when the
	// asking page's stream had them first: Cancel stop answers only once its
	// action ends, while that page's stream is still open. A page that swaps
	// the answer in keeps the toast it already shows (DESIGN 6, "Toasts").
	// The reload a switch makes goes on from the page it reloads, which
	// lost its toasts, so it shows those that page had not shown, even when
	// another page, reloaded first, had them.
	if from, ok := s.runs.movedFrom(r); ok {
		p.Toasted = marksOf(p.Toasted, from)
	} else if followsOwnAction(r) {
		p.Toasted = shownByPage(p.Toasted)
	}
	// A result's toast shows once: the next load leaves it out, while its
	// Undo row stays (DESIGN 6, "Toasts").
	p.ToastSeq = seq
	s.runs.pageToasts(sum.ID, seq, toastKeys(p.ResultToasts()))
	s.page(w, r, http.StatusOK, u.Username, p)
}

// recentSnapshotCount is how many of the newest snapshots the Server page lists.
const recentSnapshotCount = 3

// recentSnapshots is the world's newest few snapshots for the Server page,
// read at page load and by the live stream when an operation ends.
// failed is true when the read failed, which is logged.
func (s *server) recentSnapshots(id string) (list []world.Snapshot, failed bool) {
	list, err := s.worlds.Snapshots(id)
	if err != nil {
		s.log.Error("read recent snapshots", "world", id, "error", err)
		return nil, true
	}
	return list[:min(len(list), recentSnapshotCount)], false
}

// startable returns the world in the path when it is the active one, the
// only world a start may run (SPEC 7.3). Otherwise it answers the request.
func (s *server) startable(w http.ResponseWriter, r *http.Request, u store.User) (world.Summary, bool) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return world.Summary{}, false
	}
	if !sum.Active {
		s.page(w, r, http.StatusConflict, u.Username, ErrorPage{Status: http.StatusConflict,
			Detail: i18n.M("server.start.not_active")})
		return world.Summary{}, false
	}
	return sum, true
}

// begin runs an action in the background and sends the admin to the
// server page, which follows it live. That load is the admin's own
// (ownResultQuery): the page that posted keeps its stream open until the
// answer arrives, so an action that ends at once may have its toast sent
// there first; the load shows it all the same (DESIGN 6, "Toasts").
func (s *server) begin(w http.ResponseWriter, r *http.Request, id string, holdsLock bool, do func(ctx context.Context) actionResult) {
	s.beginOn(w, r, []string{id}, holdsLock, do)
}

// beginOn is begin for an action on several worlds. It reports whether the
// action started; if not, the page has been answered.
func (s *server) beginOn(w http.ResponseWriter, r *http.Request, ids []string, holdsLock bool, do func(ctx context.Context) actionResult) bool {
	return s.beginTo(w, r, PathServerResult, ids, holdsLock, do)
}

// beginTo is beginOn sending the admin to the page at to.
func (s *server) beginTo(w http.ResponseWriter, r *http.Request, to string, ids []string, holdsLock bool, do func(ctx context.Context) actionResult) bool {
	if !s.runs.runOn(ids, holdsLock, do) {
		s.page(w, r, http.StatusServiceUnavailable, "", ErrorPage{Status: http.StatusServiceUnavailable,
			Detail: i18n.M("server.shutting_down")})
		return false
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return true
}

// ownResultQuery marks a Server page load that follows the admin's own
// action, whose result the page then moves focus to.
const (
	ownResultQuery = "?result=1"
	// PathServerResult is the Server page after the admin's own action.
	PathServerResult = PathServer + ownResultQuery
)

// flowResultQuery marks the Mods tab after step 2's install in the guided
// Generate, which goes on to step 3 once the install ends well (SPEC 5.6).
const flowResultQuery = "?result=next"

func followsOwnAction(r *http.Request) bool {
	return r.URL.RawQuery == strings.TrimPrefix(ownResultQuery, "?")
}

// finish logs an action's error that the admin cannot fix, then returns
// the result to keep.
func (s *server) finish(id, action string, err error) actionResult {
	if err != nil {
		status, _ := gameError(err)
		// A download's cause is not shown, so it is logged unless it is the
		// plain "no such image".
		de, failedDownload := errors.AsType[*game.ImageDownloadError](err)
		// Shutdown cancels a running action; that is not a fault.
		if errors.Is(err, context.Canceled) {
			return actionResult{Action: action, Err: err}
		}
		if status == http.StatusInternalServerError || failedDownload && !de.NotFound {
			s.log.Error("server control", "world", id, "action", action, "error", err)
		} else if errors.Is(err, game.ErrRCONUnreachable) {
			// The page shows the plain refusal; the transport's own error is
			// kept here.
			s.log.Warn("server control", "world", id, "action", action, "error", err)
		}
	}
	res := actionResult{Action: action, Err: err}
	if errors.Is(err, game.ErrStopCancelled) {
		if o := s.game.Status(id).Operation; o != nil {
			res.Op = o.ID
		}
	}
	return res
}

// handleStart starts the active world (SPEC 7.3). "anyway" starts despite
// the pre-start check's problems; the refusal box sends it (7.4).
func (s *server) handleStart(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.startable(w, r, u)
	if !ok {
		return
	}
	opts := anywayOptions(r)
	by := actor(u)
	s.begin(w, r, sum.ID, true, func(ctx context.Context) actionResult {
		return s.finish(sum.ID, game.AuditStart, s.game.Start(ctx, sum.ID, by, opts))
	})
}

// CountdownForm is the stop countdown choice (SPEC 7.6), and who would
// be warned.
type CountdownForm struct {
	Countdown      string
	CountdownError i18n.Msg
	Online         Online
}

// readCountdown reads the countdown field. A problem is worded for the
// field; an empty field means the countdown setting, and 0 means no warning
// (SPEC 7.6).
func (s *server) readCountdown(r *http.Request) (CountdownForm, game.StopOptions) {
	f := CountdownForm{Countdown: strings.TrimSpace(r.PostFormValue("countdown"))}
	if f.Countdown == "" {
		return f, game.StopOptions{Countdown: s.stopCountdown(r.Context())}
	}
	n, err := strconv.Atoi(f.Countdown)
	if err != nil || !countdownInRange(n) {
		f.CountdownError = i18n.M("server.countdown.invalid", "max", maxCountdownSeconds)
		return f, game.StopOptions{}
	}
	return f, game.StopOptions{Countdown: time.Duration(n) * time.Second}
}

// stopSeconds is the stop countdown setting in whole seconds.
func (s *server) stopSeconds(ctx context.Context) int {
	return int(s.stopCountdown(ctx) / time.Second)
}

// countdownForm is the countdown form showing the app setting (SPEC 7.6).
func (s *server) countdownForm(ctx context.Context) CountdownForm {
	return CountdownForm{Countdown: strconv.Itoa(s.stopSeconds(ctx))}
}

// Online is who is in the game, for a form that stops it (SPEC 7.6, 7.7).
// Asked is false when the game is not running, so the form says nothing.
type Online struct {
	Asked, Failed bool
	Names         []string
}

// online asks the game who is online, when it is running.
func (s *server) online(ctx context.Context, id string) Online {
	if s.game.Status(id).State != game.StateRunning {
		return Online{}
	}
	ctx, cancel := context.WithTimeout(ctx, playersLimit)
	defer cancel()
	players, err := s.game.Players(ctx, id)
	o := Online{Asked: true, Failed: err != nil}
	for _, pl := range players {
		o.Names = append(o.Names, pl.Name)
	}
	return o
}

// seen is the roster as a preview showed it, for its confirm to compare
// (SPEC 21.8): whether it was asked and read, and who was on, in any order.
func (o Online) seen() string {
	return fmt.Sprintf("%v|%v|%q", o.Asked, o.Failed, slices.Sorted(slices.Values(o.Names)))
}

// Text names who is online.
func (o Online) Text() i18n.Msg {
	switch {
	case o.Failed:
		return i18n.M("server.online.failed")
	case len(o.Names) == 0:
		return i18n.M("server.online.nobody")
	}
	return i18n.M("server.online.names", "count", len(o.Names), "names", strings.Join(o.Names, ", "))
}

// Disconnected says who a forced stop disconnects.
func (o Online) Disconnected() i18n.Msg {
	switch {
	case !o.Asked || o.Failed:
		return i18n.M("server.online.disconnected_unknown")
	case len(o.Names) == 0:
		return i18n.M("server.online.nobody")
	}
	return i18n.M("server.online.disconnected", "names", strings.Join(o.Names, ", "))
}

// StopPage asks how to warn players before a stop or restart (SPEC 7.5,
// 7.6, 7.8).
type StopPage struct {
	World   world.Summary
	Restart bool
	// From is the page the person came from, already checked by returnPath;
	// Cancel returns there. Empty means the Server page.
	From string
	CountdownForm
}

func (StopPage) templateName() string { return "stop" }
func (StopPage) navItem() string      { return PathServer }
func (p StopPage) hasErrors() bool    { return !p.CountdownError.IsZero() }

// Problems lists the countdown field's error for the summary.
func (p StopPage) Problems() []Problem {
	return problems(Problem{"countdown", p.CountdownError})
}

// legacyReturnQuery is the old name of returnField on the stop and restart
// pages, still read for links made before the rename.
const legacyReturnQuery = "from"

// stopReturn is where a stop page's Cancel goes: the page its address names
// as returnField or, when it has none, as legacyReturnQuery; "" unless that
// is one of Foreman's own pages (SPEC 14.17).
func stopReturn(r *http.Request) string {
	q := r.URL.Query()
	if q.Has(returnField) {
		return returnPath(q.Get(returnField))
	}
	return returnPath(q.Get(legacyReturnQuery))
}

// Path is where the form posts. It carries From, so a refused countdown shows
// the page again with the same way back.
func (p StopPage) Path() string {
	to := worldURL(PathGameStop, p.World.ID)
	if p.Restart {
		to = worldURL(PathGameRestart, p.World.ID)
	}
	return withReturn(to, p.From)
}

// Back is where Cancel goes.
func (p StopPage) Back() string {
	if p.From != "" {
		return p.From
	}
	return PathServer
}

func (s *server) handleStopForm(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	restart := strings.HasSuffix(r.URL.Path, "/restart")
	form := s.countdownForm(r.Context())
	form.Online = s.online(r.Context(), sum.ID)
	s.page(w, r, http.StatusOK, u.Username, StopPage{World: sum, Restart: restart, From: stopReturn(r), CountdownForm: form})
}

// handleStop stops or restarts a world's game gracefully (SPEC 7.6, 7.8).
func (s *server) handleStop(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	restart := strings.HasSuffix(r.URL.Path, "/restart")
	var sum world.Summary
	var ok bool
	if restart {
		sum, ok = s.startable(w, r, u)
	} else {
		sum, ok = s.findWorld(w, r, u)
	}
	if !ok {
		return
	}
	form, stop := s.readCountdown(r)
	if !form.CountdownError.IsZero() {
		form.Online = s.online(r.Context(), sum.ID)
		s.page(w, r, http.StatusBadRequest, u.Username, StopPage{World: sum, Restart: restart, From: stopReturn(r), CountdownForm: form})
		return
	}
	by, opts := actor(u), anywayOptions(r)
	s.begin(w, r, sum.ID, true, func(ctx context.Context) actionResult {
		if restart {
			err := s.game.Restart(ctx, sum.ID, by, stop, opts)
			return s.finish(sum.ID, game.AuditRestart, err)
		}
		return s.finish(sum.ID, game.AuditStop, s.game.Stop(ctx, sum.ID, by, stop))
	})
}

// anywayOptions reads a go-ahead anyway and the fingerprint of what its box
// showed; the controller refuses it when that no longer holds (SPEC 7.4).
func anywayOptions(r *http.Request) game.StartOptions {
	return game.StartOptions{Anyway: r.PostFormValue("anyway") == "1", Seen: r.PostFormValue("seen")}
}

// ForceStopPage confirms a forced stop (SPEC 7.7).
type ForceStopPage struct {
	World  world.Summary
	Online Online
}

// Will is the confirm page's list of what the stop does, which the
// force_stop preview gives too (SPEC 7.7, 21.8). Lines adds who is
// disconnected to the second line, so the lose line stays second.
func (p ForceStopPage) Will() []i18n.Msg {
	lose := i18n.M("server.force.lose")
	if !p.World.LastPlayed.IsZero() {
		lose = i18n.M("server.force.lose_since", "time", momentUTC(p.World.LastPlayed))
	}
	return []i18n.Msg{i18n.M("server.force.at_once"), lose, i18n.M("server.force.interrupt"), i18n.M("server.force.no_snapshot")}
}

// ConfirmLine is one item of a confirm page's list: Text, then Then after a
// space when it is set. ID, when set, is the item's id. The page and the
// matching two-step tool's preview both take it from one builder, so their
// words cannot drift apart (SPEC 21.8).
type ConfirmLine struct {
	ID   string
	Text i18n.Msg
	Then i18n.Msg
}

// English is the line as a two-step tool's preview gives it.
func (l ConfirmLine) English() string {
	if l.Then.IsZero() {
		return inEnglish(l.Text)
	}
	return inEnglish(l.Text) + " " + inEnglish(l.Then)
}

// Lines is the confirm page's list: Will, with who is disconnected added to
// the second line, what is lost. The force_stop preview gives Will alone and
// lists those players apart, as untrusted.
func (p ForceStopPage) Lines() []ConfirmLine {
	will := p.Will()
	lines := make([]ConfirmLine, len(will))
	for i, m := range will {
		lines[i].Text = m
	}
	lines[1].Then = p.Online.Disconnected()
	return lines
}

func (ForceStopPage) templateName() string { return "forcestop" }
func (ForceStopPage) navItem() string      { return PathServer }

// Path is where the confirmation posts.
func (p ForceStopPage) Path() string { return worldURL(PathGameForce, p.World.ID) }

func (s *server) handleForceStopForm(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, ForceStopPage{World: sum, Online: s.online(r.Context(), sum.ID)})
}

// handleForceStop stops the game without saving (SPEC 7.7).
func (s *server) handleForceStop(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	by := actor(u)
	s.begin(w, r, sum.ID, true, func(ctx context.Context) actionResult {
		return s.finish(sum.ID, game.AuditForceStop, s.game.ForceStop(ctx, sum.ID, by))
	})
}

// handlePull downloads the world's pinned game image (SPEC 3.7).
func (s *server) handlePull(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	by := actor(u)
	// The Server page shows only the active world, so another world's
	// download shows on its own page (SPEC 3.7).
	to := PathServerResult
	if !sum.Active {
		to = worldPath(sum.ID)
	}
	s.beginTo(w, r, to, []string{sum.ID}, false, func(ctx context.Context) actionResult {
		return s.finish(sum.ID, game.AuditImageDownload, s.game.PullImage(ctx, sum.ID, by))
	})
}

// handleDismissResult closes the Done box of the world in the path, when the
// form names the result the page showed (SPEC 17.9). An htmx request gets
// no body, since the page removes the box itself.
func (s *server) handleDismissResult(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	if at, err := strconv.ParseInt(r.PostFormValue("at"), 10, 64); err == nil {
		s.runs.dismiss(sum.ID, at)
	}
	if isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, PathServer, http.StatusSeeOther)
}

// cancelStop ends a world's stop countdown. The action is marked cancelled
// first so its result is not reported as a stop; the mark is lifted when
// there was nothing to cancel.
func (s *server) cancelStop(ctx context.Context, id string, by game.Actor) error {
	s.runs.markCancelled(id)
	err := s.game.CancelStop(ctx, id, by)
	if err != nil {
		s.runs.unmarkCancelled(id)
	}
	return err
}

// handleCancelStop ends the stop countdown on the world in the path, so the
// action that began it ends with nothing changed (SPEC 7.6). It returns once
// that action has ended, so the Server page shows how it ended.
func (s *server) handleCancelStop(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	// A countdown that ended just before the cancel has nothing to cancel;
	// the Server page shows how the action went on.
	err := s.cancelStop(r.Context(), sum.ID, actor(u))
	if err != nil && !errors.Is(err, game.ErrNoCountdown) {
		if status, msg, ok := s.gameRefusal(w, r, u, "cancel the stop", err); ok {
			s.page(w, r, status, u.Username, ErrorPage{Status: status, Detail: msg})
		}
		return
	}
	http.Redirect(w, r, PathServerResult, http.StatusSeeOther)
}
