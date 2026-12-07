package web

import (
	"context"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// liveRegions are the parts of the server page a live update replaces.
// Each is sent only when it changed, so an update to one never moves focus
// out of another.
var liveRegions = []string{"active", "facts", "playtime", "saveplayers", "loads", "schedule", "disk", "players", "control", "snaps"}

// reconnectAfter is how soon a browser reconnects after a stream ends, so
// a stream that ends by design (proxyStreamLimit) is back before the page
// says live updates stopped.
const reconnectAfter = 2 * time.Second

// handleEvents streams a world's server page as server-sent events (SPEC
// 16.3): each region's HTML whenever it changes, starting with all of them,
// so a page that reconnects misses nothing. The stream ends when its user
// is no longer signed in, when the page falls too far behind, and first of
// all at shutdown.
func (s *server) handleEvents(w http.ResponseWriter, r *http.Request, u store.User) {
	// A world that is not there gets no record of its own in the
	// controller, which Watch would make.
	id := r.PathValue("id")
	// Counted, and the wake-up channel taken, before the world is read, so
	// a rename meanwhile is read again, and one after the read wakes the
	// stream instead of being missed in the gap before it listens (SPEC
	// 16.3).
	edits := s.runs.edits(id)
	results := s.runs.watch()
	if err := s.worlds.FolderThere(id); err != nil {
		// A world moved away after its page was drawn, or while its
		// stream reconnects, sends the page to load again; a "not found"
		// would only have the browser ask again for as long as it is open.
		// A restore swaps the folder in two renames, so a miss counts only
		// when it is seen twice and no action runs on the world. Only the
		// active world, whose page this stream is, gets this; any other id
		// is "not found", so the address tells nothing (SPEC 14).
		if world.ValidID(id) && goneErr(err) && s.isActiveWorld(r.Context(), id) && s.stillGone(r.Context(), id) {
			s.streamGone(w, r, id)
			return
		}
		s.notFoundOrFail(w, r, u, "read world", err)
		return
	}
	view, updates, stop := s.game.Watch(id)
	defer stop()
	// The world is read after the watch begins, so an operation that ends
	// meanwhile either is already in the first status, and the row read
	// after it is current, or comes as an update, which reads it again
	// (SPEC 7.2).
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	streamOpenRead()
	if !s.trackStream(w, r) {
		return
	}
	defer s.runs.wg.Done()
	opened := s.now()
	out, err := s.openStream(w, localeOf(r))
	if err != nil {
		return
	}
	out.doneOp, _ = strconv.ParseUint(r.URL.Query().Get(doneOpParam), 10, 64)
	out.toastSeq, _ = strconv.ParseUint(r.URL.Query().Get(toastSeqParam), 10, 64)
	out.shown = shownState(r)
	out.shownFail, out.failKnown = shownFailure(r)
	out.shownOnline, out.onlineKnown = shownOnline(r)
	out.toasted = func(keys []string) { s.runs.streamToasts(sum.ID, keys, out.toastSeq) }

	scheduled := s.scheduleChanged()
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	st, changed := view.Status, true
	// The snapshot card is read when the stream opens and again when an
	// operation ends, an action stores its result, or a snapshot is taken
	// or deleted inline on the Snapshots page, as each may follow a
	// snapshot (SPEC 6.1). The world's own row, read as the stream opened,
	// is read again only when an operation on this world ends, as an update
	// or restore may have changed the version a stopped game shows (SPEC
	// 7.2); the results of other worlds' actions wake every stream, and
	// reading a world sums its disk use. Every status is looked at for an
	// end, not only the newest, since another operation may begin before
	// the stream looks.
	var snaps []world.Snapshot
	snapsFailed, reread, rereadWorld, warned := false, true, false, false
	ends := opEnds{}
	ends.see(st)
	see := func(next game.Status) {
		st = next
		if ends.see(next) {
			reread, rereadWorld = true, true
		}
	}
	// A folder found missing is looked for again soon after, and the page
	// loads again only when it is still missing and no operation runs on
	// the world: a restore's two renames leave it missing for a moment
	// (SPEC 6.5), and a reload then would find no world to show.
	missed := false
	var recheck <-chan time.Time
	gone := func() bool {
		if !s.worldGone(sum.ID) || s.opRunning(sum.ID) {
			missed, recheck = false, nil
			return false
		}
		if missed {
			return true
		}
		missed, recheck = true, time.After(goneRecheck)
		return false
	}
	// The loop ends at a return, or at a break when the world is gone.
loop:
	for {
		if changed {
			if reread {
				snaps, snapsFailed = s.recentSnapshots(sum.ID)
				reread = false
			}
			if rereadWorld {
				rereadWorld = false
				fresh, err := streamWorld(s, r.Context(), sum.ID)
				switch {
				case err == nil:
					sum = fresh
				case errors.Is(err, fs.ErrNotExist):
					break loop
				case !warned:
					// The page goes on with the row it has.
					s.log.Warn("read the live Server page's world again", "world", sum.ID, "error", err)
					warned = true
				}
			}
			p := s.serverPage(r.Context(), sum, st)
			p.Admin = isAdmin(u)
			p.RecentSnapshots, p.RecentFailed = snaps, snapsFailed
			if err := out.send(p); err != nil {
				return
			}
		}
		changed = true
		select {
		case <-r.Context().Done():
			return
		case <-s.runs.ctx.Done():
			return
		case up, open := <-updates:
			if !open {
				return
			}
			// Only the newest status waiting is sent, so a slow send (the
			// player list asks the game over RCON) never falls behind.
			if changed, open = takeUpdates(up, updates, see); !open {
				return
			}
		case <-results:
			// A delete wakes every stream too, so its world's page loads
			// again soon after.
			if gone() {
				break loop
			}
			results, reread = s.runs.watch(), true
			// A rename changes the world's own row (SPEC 16.3).
			if n := s.runs.edits(sum.ID); n != edits {
				edits, rereadWorld = n, true
			}
			see(s.game.Status(sum.ID))
		case <-scheduled:
			// The schedule's wait, countdown, skip or next time changed
			// (DESIGN 8.15).
			scheduled = s.scheduleChanged()
		case <-beat.C:
			if !s.heartbeat(r, opened, out) {
				return
			}
			// A folder moved away outside Foreman ends no operation, so
			// the heartbeat looks for it, cheaply, without reading the
			// world (SPEC 17.9).
			if gone() {
				break loop
			}
			changed = false
		case <-recheck:
			if gone() {
				break loop
			}
			changed = false
		}
	}
	// The world is gone: the page loads again, to show what a page load
	// would.
	_ = out.reload(s.goneSentence(r.Context(), sum.ID))
}

// streamWorld reads a live Server page's world again; tests count the reads.
var streamWorld = func(s *server, ctx context.Context, id string) (world.Summary, error) {
	return s.worlds.Get(ctx, id)
}

// streamOpenRead runs once a stream opening has read its world; tests run
// an operation there.
var streamOpenRead = func() {}

// goneSentence is read out after the page of world gone loads again: the
// world the page now shows, or that none is active. The world gone is
// never named as the active one.
func (s *server) goneSentence(ctx context.Context, gone string) i18n.Msg {
	if sum, found, err := s.activeWorld(ctx); err == nil && found && sum.ID != gone {
		return i18n.M("server.switch.moved", "world", sum.Name)
	}
	return i18n.M("server.none.heading")
}

// isActiveWorld says whether id is the world the store has as active.
func (s *server) isActiveWorld(ctx context.Context, id string) bool {
	active, found, err := s.store.ActiveWorld(ctx)
	return err == nil && found && active == id
}

// worldGone says whether world id's folder is no longer there. Any other
// fault reading it is left to the next read of the world.
func (s *server) worldGone(id string) bool {
	return goneErr(streamFolderThere(s, id))
}

// streamFolderThere is the live stream's check for its world's folder;
// tests make it miss.
var streamFolderThere = func(s *server, id string) error { return s.worlds.FolderThere(id) }

// goneRecheck is how soon a stream looks again for a folder it found
// missing.
var goneRecheck = time.Second

// goneErr says whether err, from opening a world's folder, means it is not
// there.
func goneErr(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, world.ErrNotFolder)
}

// opRunning says whether an operation runs on world id, or an action the
// web started there has not ended. Only a stream that watches the world
// asks the controller, which keeps a record of every world asked about.
func (s *server) opRunning(id string) bool {
	if o := s.game.Status(id).Operation; o.Running() {
		return true
	}
	return s.runs.state(id).Running
}

// stillGone says whether world id's folder, found missing as a stream
// opens, is missing again goneRecheck later, with no action running on it
// either time. It does not ask the controller, which would keep a record
// for any address asked about.
func (s *server) stillGone(ctx context.Context, id string) bool {
	if s.runs.state(id).Running {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(goneRecheck):
	}
	return s.worldGone(id) && !s.runs.state(id).Running
}

// streamGone answers the stream of a world that is not there with one
// event, which loads the page again, and ends it.
func (s *server) streamGone(w http.ResponseWriter, r *http.Request, id string) {
	if !s.trackStream(w, r) {
		return
	}
	defer s.runs.wg.Done()
	out, err := s.openStream(w, localeOf(r))
	if err != nil {
		return
	}
	_ = out.reload(s.goneSentence(r.Context(), id))
}

// opEnds notes the operations a stream has seen end, by their IDs, which
// only grow.
type opEnds struct{ last uint64 }

// see reports whether st shows an operation that ended after every one
// seen before.
func (e *opEnds) see(st game.Status) bool {
	if o := st.Operation; o != nil && o.Done && o.ID > e.last {
		e.last = o.ID
		return true
	}
	return false
}

// wakesServerPage says whether an update of this kind makes a live Server
// page draw its regions again: the state's, and a change to the players
// record, whose play time and count the page shows (SPEC 8.15). Console
// lines and other kinds do not.
func wakesServerPage(k game.UpdateKind) bool {
	return k == game.UpdateStatus || k == game.UpdateSavePlayers
}

// snapshotsChanged wakes the live Server pages to read their snapshot card
// again, after a snapshot was taken or deleted outside a task (SPEC 6.1,
// 16.3).
func (g *gameRuns) snapshotsChanged() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.changedLocked()
}

// worldEdited wakes the live Server pages after world id's own record
// changed outside an action, as a rename does, so its page reads the world
// again (SPEC 16.3).
func (g *gameRuns) worldEdited(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.edited[id]++
	g.changedLocked()
}

// edits counts the changes worldEdited noted for world id.
func (g *gameRuns) edits(id string) uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.edited[id]
}

// trackStream counts a stream as in flight, so shutdown waits for it to
// end, or answers 503 once shutdown has begun. A stream it counts must call
// s.runs.wg.Done when it ends.
func (s *server) trackStream(w http.ResponseWriter, r *http.Request) bool {
	if !s.runs.track() {
		http.Error(w, localeOf(r).T("server.stream.shutting_down"), http.StatusServiceUnavailable)
		return false
	}
	return true
}

// heartbeat keeps a stream's connection open while its user is still
// signed in. It is false when the stream must end.
func (s *server) heartbeat(r *http.Request, opened time.Time, out *liveStream) bool {
	return s.stillSignedIn(r, opened) && out.comment() == nil
}

// takeUpdates takes up and every update already waiting after it, handing
// each status to see, so an end followed at once by another beginning is
// still seen (SPEC 7.2). changed says whether any wakes the page; open is
// false when updates has closed.
func takeUpdates(up game.Update, updates <-chan game.Update, see func(game.Status)) (changed, open bool) {
	take := func(up game.Update) {
		if up.Kind == game.UpdateStatus {
			see(up.Status)
		}
		changed = changed || wakesServerPage(up.Kind)
	}
	take(up)
	return changed, drain(updates, take)
}

// drain hands take every update already waiting, without blocking, so one
// event carries them all. It is false when updates has closed.
func drain(updates <-chan game.Update, take func(game.Update)) bool {
	for {
		select {
		case up, open := <-updates:
			if !open {
				return false
			}
			take(up)
		default:
			return true
		}
	}
}

// openStream starts a server-sent event response.
func (s *server) openStream(w http.ResponseWriter, loc i18n.Locale) (*liveStream, error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // proxies must pass each event on at once
	w.WriteHeader(http.StatusOK)
	l := &liveStream{w: w, rc: http.NewResponseController(w), render: s.render, loc: loc, sent: map[string]string{}}
	if _, err := w.Write([]byte("retry: " + strconv.Itoa(int(reconnectAfter/time.Millisecond)) + "\n\n")); err != nil {
		return nil, err
	}
	return l, nil
}

// liveStream writes server-sent events.
type liveStream struct {
	w      http.ResponseWriter
	rc     *http.ResponseController
	render *Renderer
	loc    i18n.Locale       // the language the page was opened in
	sent   map[string]string // the last HTML sent for each region
	// started is set after the first send, which reads out only a state
	// the page does not show already.
	started bool
	// shown is the state the page shows when the stream opens, or "" when
	// that is not known.
	shown game.State
	// shownFail is the key of the failure the page shows when the stream
	// opens, "" for none, when failKnown; a page that does not say leaves
	// failKnown false.
	shownFail string
	failKnown bool
	state     game.State // the last state sent
	fail      string     // the key of the last failure sent, or ""
	result    string     // the last results sent, as read out
	// toastsSeen holds the keys of the result toasts this connection has
	// had, sent or already on the page, so each is sent once (DESIGN 6).
	toastsSeen map[string]bool
	// toasted notes the keys of the toasts sent, so a later page load
	// leaves them out; nil in tests.
	toasted func(keys []string)
	// toastSeq is the page's ToastSeq: the toasts marked by then the page
	// showed or left out on purpose, and the name its stream marks with.
	toastSeq uint64
	moved    bool // the page was told to follow a switch
	// doneOp is the ID of the last ended operation the page has seen.
	doneOp uint64
	// fix is the path of the main fix of the refusal the page last showed,
	// or "".
	fix string
	// online is who the players panel last marked online, when listed: a
	// list that was not known is not kept, so it is not compared with.
	online []string
	listed bool
	// shownOnline is who the page's players panel listed online when the
	// stream opens, when onlineKnown; a page that does not say leaves
	// onlineKnown false.
	shownOnline []string
	onlineKnown bool
}

// modsRecheckEvent tells the Server page to load its mods notice again.
const modsRecheckEvent = "mods"

// doneOpParam on the stream's address names the ended operation the page
// was drawn with, so the stream does not reload a notice already current.
const doneOpParam = "op"

// toastSeqParam on the stream's address is the page's ToastSeq.
const toastSeqParam = "toasted"

// shownStateParam on the stream's address is the state the page was drawn
// with, so a change before the stream opens is read out (DESIGN 7.5).
const shownStateParam = "shown"

// shownFailureParam on the stream's address is the key of the failure the
// page was drawn with, empty for none, so a failure before the stream opens
// is read out with its reason (DESIGN 7.5).
const shownFailureParam = "failed"

// shownOnlineParam on the stream's address is who the page's players panel
// was drawn listing online, one name per line, so a join or leave before
// the stream opens is read out (SPEC 8.1, 16.3).
const shownOnlineParam = "online"

// The bounds of shownOnlineParam, which is client input. A page that lists
// more, or longer names, leaves it out and its stream says what it did
// before. The bytes are counted encoded, as the address carries them, since
// a name outside ASCII takes about three times its bytes there; they keep
// the address well inside what a proxy takes.
const (
	maxShownOnline      = 100
	maxShownOnlineBytes = 2048
)

// shownOnlineValue is names as shownOnlineParam carries them, and false
// when they are past its bounds.
func shownOnlineValue(names []string) (string, bool) {
	v := strings.Join(names, "\n")
	return v, len(names) <= maxShownOnline && len(url.QueryEscape(v)) <= maxShownOnlineBytes
}

// shownOnline is who the page lists online as its stream opens: the names
// it was drawn with. known is false for a page that does not name them, for
// a value past its bounds or with an empty name or a control character in
// one, and after a reconnect, where the page shows what its stream last
// sent rather than what it was drawn with.
func shownOnline(r *http.Request) (names []string, known bool) {
	vs, ok := r.URL.Query()[shownOnlineParam]
	if !ok || len(vs) != 1 || len(url.QueryEscape(vs[0])) > maxShownOnlineBytes {
		return nil, false
	}
	if _, _, ok := lastEventID(r); ok {
		return nil, false
	}
	if vs[0] == "" {
		return nil, true
	}
	names = strings.Split(vs[0], "\n")
	if len(names) > maxShownOnline {
		return nil, false
	}
	for _, n := range names {
		if n == "" || strings.ContainsFunc(n, unicode.IsControl) {
			return nil, false
		}
	}
	return names, true
}

// gameEventsURL is the address of world id's stream for a page drawn in
// state shown, with the page's other values in q.
func gameEventsURL(id string, shown game.State, q url.Values) string {
	if q == nil {
		q = url.Values{}
	}
	q.Set(shownStateParam, string(shown))
	return worldURL(PathGameEvents, id) + "?" + q.Encode()
}

// shownState is the state the page shows as its stream opens: after a
// reconnect, the last one its stream sent, which the browser names in
// Last-Event-ID; before that, the one it was drawn with. A Last-Event-ID
// that names no state is not the stream's own, so the address's is used.
// It is "" when neither names a state.
func shownState(r *http.Request) game.State {
	if s, _, ok := lastEventID(r); ok {
		return s
	}
	if s := game.State(r.URL.Query().Get(shownStateParam)); slices.Contains(game.States, s) {
		return s
	}
	return ""
}

// shownFailure is the key of the failure the page shows as its stream
// opens, the way shownState finds its state: after a reconnect, the one its
// stream last sent; before that, the one it was drawn with. known is false
// for a page that shows no failures, whose address does not name one, as
// the Console and Chat pages' do not.
func shownFailure(r *http.Request) (key string, known bool) {
	q := r.URL.Query()
	if !q.Has(shownFailureParam) {
		return "", false
	}
	if _, fail, ok := lastEventID(r); ok {
		return fail, true
	}
	return q.Get(shownFailureParam), true
}

// lastEventID reads the Last-Event-ID the stream's own events carry: the
// state sent, then the key of the failure sent after a space, if any. ok is
// false when it is not one of the stream's own.
func lastEventID(r *http.Request) (state game.State, fail string, ok bool) {
	s, fail, _ := strings.Cut(r.Header.Get("Last-Event-ID"), " ")
	state = game.State(s)
	return state, fail, slices.Contains(game.States, state)
}

// ModNoticeTrigger loads the mods notice with the page, and again each time
// an operation on the world ends.
func (ServerPage) ModNoticeTrigger() string { return "load, sse:" + modsRecheckEvent }

// newToasts are p's result toasts this connection has not had. On the first
// send, the page already shows its toasts, or left them out as shown
// before, so only these go: one no page has shown, from a result that landed
// between the page's load and the stream's opening, and one another page
// showed after this one was drawn. A reconnect's first send skips those this
// page's own stream sent before; live.js drops any toast the page has had.
func (l *liveStream) newToasts(p ServerPage) []Toast {
	if l.toastsSeen == nil {
		l.toastsSeen = map[string]bool{}
	}
	var out []Toast
	for _, t := range p.resultToasts() {
		if l.toastsSeen[t.Key] {
			continue
		}
		l.toastsSeen[t.Key] = true
		if m, shown := p.Toasted[t.Key]; l.started || !shown || m.At > l.toastSeq && m.Page != l.toastSeq {
			out = append(out, t)
		}
	}
	return out
}

// sayToasts reads the update's result toasts in its sentence, before it,
// when it has one: the two would otherwise go to #announcer apart, and the
// later would replace the earlier before it was read (DESIGN 6, 7.5). Each
// toast so read is marked, so toast.js does not read it again. An error
// toast is read through #alerts, so it is left alone; and only a toast this
// stream sends after its first send is surely new to the page, since
// live.js drops one the page already has.
func (l *liveStream) sayToasts(p *ServerPage, say i18n.Msg) i18n.Msg {
	if say.IsZero() || !l.started {
		return say
	}
	var done []i18n.Msg
	for i, t := range p.LiveToasts {
		if t.Error {
			continue
		}
		p.LiveToasts[i].Said = true
		done = append(done, labelled(i18n.M("common.label.done"), t.Text))
	}
	if len(done) == 0 {
		return say
	}
	return join(done[0], append(done[1:], say)...)
}

// The events a live send writes besides the regions.
const (
	toastEvent    = "toast"
	announceEvent = "announce"
	movedEvent    = "moved"
)

// liveUpdate is what one send says besides the regions: the page with its
// new toasts, the sentence for #announcer, whether the mods notice asks
// again, and whether the page follows a switch.
type liveUpdate struct {
	page    ServerPage
	say     i18n.Msg
	recheck bool
	moved   bool
}

// send writes each region of p that changed since the last send, and what
// next says goes with them.
func (l *liveStream) send(p ServerPage) error {
	return l.write(l.next(p))
}

// next works out what the send of p says, and notes it as said; it writes
// nothing. A new result, or else a new state, goes to #announcer (DESIGN
// 7.5). A failed result stays on the page, so it must not silence the
// state changes after it.
func (l *liveStream) next(p ServerPage) liveUpdate {
	p.Live = true
	result := l.loc.Format(resultAnnouncement(p))
	var say i18n.Msg
	// A new result's toasts read themselves out, so only a failure, which
	// stays on the plate, is said here (DESIGN 6, "Toasts"). A failure
	// already said is not said again when only the results around it
	// change, such as the stop that ended a start (SPEC 7.6).
	p.LiveToasts = l.newToasts(p)
	if l.started && result != "" && result != l.result && p.failureKey() != l.fail {
		say = failureAnnouncement(p)
	}
	// The first send says a failure the page does not show, such as one
	// while the stream was away, when the page says which one it shows.
	if fail := p.failureKey(); !l.started && l.failKnown && fail != "" && fail != l.shownFail {
		say = failureAnnouncement(p)
	}
	// The first send says a state only when the page shows another one,
	// such as a crash between the page's drawing and the stream's opening.
	before, known := l.state, l.started
	if !l.started {
		before, known = l.shown, l.shown != ""
	}
	if say.IsZero() && known && before != p.Status.State {
		say = announcement(p.Status.State)
	}
	if !say.IsZero() && !p.StartBlocked().IsZero() {
		say = join(say, blockedAnnouncement)
	}
	// Joins and leaves while the game runs are one sentence per update, not
	// one per row the panel moves (SPEC 8.1, 16.3).
	// The first send compares with who the page listed, when it says, so
	// a join or leave between the page's drawing and the stream's opening is
	// read out too; a page drawn before a start listed nobody. A game
	// starting has nobody on, so the update that finds it running reads out
	// who is. Only lists that are known are compared: a failed read of the
	// players lists nobody, but nobody left.
	online, known := p.onlineNames(), p.onlineListKnown()
	was, compare := l.online, l.listed && (l.state == game.StateRunning || l.state == game.StateStarting)
	if !l.started {
		was, compare = l.shownOnline, l.onlineKnown
	}
	if compare && known && p.Status.State == game.StateRunning {
		if m := playersChanged(was, online); !m.IsZero() {
			if say.IsZero() {
				say = m
			} else {
				say = join(say, m)
			}
		}
	}
	// When the first send's list is not known, the page's own list stands
	// until one is.
	switch {
	case known:
		l.online, l.listed = online, true
	case !l.started:
		l.online, l.listed = l.shownOnline, l.onlineKnown
	}
	say = l.sayToasts(&p, say)
	// An operation that has just ended may have fixed a mod players could
	// not download, or brought one in, so the mods notice asks again
	// (SPEC 9.3).
	recheck := false
	if o := p.Status.Operation; o != nil && o.Done && o.ID != l.doneOp {
		recheck, l.doneOp = true, o.ID
	}
	// A refusal that carries the fix for the mods notice's plan takes the
	// notice's own button away, and a refusal that goes brings it back. The
	// result may be stored after the operation ends or by another admin's
	// request, so the notice asks again whenever the refusal's fix changes.
	fix := ""
	if f := p.Failure(); f != nil && f.Fix != nil {
		fix = f.Fix.Path
	}
	if fix != l.fix {
		recheck, l.fix = true, fix
	}
	l.started, l.state, l.result, l.fail = true, p.Status.State, result, p.failureKey()
	return liveUpdate{page: p, say: say, recheck: recheck, moved: p.Moved() && !l.moved}
}

// write sends the regions of u's page that changed since the last send,
// then u's other events, and flushes them when it wrote any.
func (l *liveStream) write(u liveUpdate) error {
	p := u.page
	wrote := false
	for _, region := range liveRegions {
		var b strings.Builder
		if err := l.render.Fragment(&b, l.loc, p, "server-"+region); err != nil {
			return err
		}
		data := b.String()
		if l.sent[region] == data {
			continue
		}
		l.sent[region] = data
		if err := l.event(region, data); err != nil {
			return err
		}
		wrote = true
	}
	// After the regions, so a notice that drops its button finds the
	// refusal's already on the page to take its focus.
	if u.recheck {
		// An event with no data is never delivered, so it carries a word.
		if err := l.event(modsRecheckEvent, "ended"); err != nil {
			return err
		}
		wrote = true
	}
	if len(p.LiveToasts) > 0 {
		var b strings.Builder
		if err := l.render.Fragment(&b, l.loc, p, "server-toast"); err != nil {
			return err
		}
		if err := l.event(toastEvent, b.String()); err != nil {
			return err
		}
		if l.toasted != nil {
			l.toasted(toastKeys(p.LiveToasts))
		}
		wrote = true
	}
	// The sentence has an event of its own, so it is never lost when no
	// region changed with it.
	if !u.say.IsZero() {
		if err := l.event(announceEvent, `<div hx-swap-oob="innerHTML:#announcer">`+html.EscapeString(l.loc.Format(u.say))+`</div>`); err != nil {
			return err
		}
		wrote = true
	}
	// The world switched away from is no longer the one the Server page
	// shows, so the page loads again to show the new one (SPEC 7.9). The
	// sentence goes along, because the reload would drop the announce event.
	if u.moved {
		if err := l.event(movedEvent, html.EscapeString(l.loc.Format(p.movedSentence()))); err != nil {
			return err
		}
		l.moved, wrote = true, true
	}
	if !wrote {
		return nil
	}
	return l.rc.Flush()
}

// reload tells the page to load again, saying the sentence after, as it
// does after a switch (SPEC 7.9).
func (l *liveStream) reload(say i18n.Msg) error {
	if err := l.event(movedEvent, html.EscapeString(l.loc.Format(say))); err != nil {
		return err
	}
	return l.rc.Flush()
}

// event writes one event; each line of data gets its own field. Its ID is
// the state sent, then the key of the failure sent, if any, which a
// reconnecting browser names in Last-Event-ID.
func (l *liveStream) event(name, data string) error {
	var b strings.Builder
	b.WriteString("event: " + name + "\n")
	for _, line := range strings.Split(strings.ReplaceAll(data, "\r", ""), "\n") {
		b.WriteString("data: " + line + "\n")
	}
	if l.state != "" {
		id := string(l.state)
		if l.fail != "" {
			id += " " + l.fail
		}
		b.WriteString("id: " + id + "\n")
	}
	b.WriteString("\n")
	_, err := l.w.Write([]byte(b.String()))
	return err
}

// comment keeps a quiet stream alive; browsers ignore it.
func (l *liveStream) comment() error {
	if _, err := l.w.Write([]byte(": still here\n\n")); err != nil {
		return err
	}
	return l.rc.Flush()
}

// stripEvent names the status strip's update on pages that stream only it.
const stripEvent = "strip"

// handleStripEvents streams the status strip's state to a signed-in page
// that has no stream of its own (SPEC 16.3, DESIGN 6 Shell). Each
// event carries only the two out-of-band swaps the Server page's facts
// carry for the strip and the Server tab, never the facts themselves. The
// stream follows the world active when it opened and ends when another
// becomes active, so the browser reconnects to the new one; it also ends
// when its user is no longer signed in and at shutdown.
func (s *server) handleStripEvents(w http.ResponseWriter, r *http.Request, _ store.User) {
	if !s.trackStream(w, r) {
		return
	}
	defer s.runs.wg.Done()
	opened := s.now()
	id, found, err := s.store.ActiveWorld(r.Context())
	if err != nil {
		if r.Context().Err() == nil {
			s.log.Error("find the active world for the strip stream", "method", r.Method, "path", r.URL.Path, "error", err)
		}
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	out, err := s.openStream(w, localeOf(r))
	if err != nil {
		return
	}
	var updates <-chan game.Update
	sent := ""
	if found {
		view, ups, stop := s.game.Watch(id)
		defer stop()
		updates = ups
		// The page was drawn with the state it shows; the first event is
		// sent anyway, so a page that reconnects misses nothing.
		if sent, err = out.strip(LiveState{State: view.Status.State, Have: true, Name: s.worldName(id)}, ""); err != nil {
			return
		}
	}
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.runs.ctx.Done():
			return
		case up, open := <-updates:
			if !open {
				return
			}
			if up.Kind != game.UpdateStatus {
				continue
			}
			// A switch makes another world active; end here so the browser
			// reconnects and follows it, rather than show the old world's
			// state.
			if s.movedOn(r, id, found) {
				return
			}
			// The name is read again each time, so a rename in place is
			// not undone by the next state (SPEC 16.3).
			if sent, err = out.strip(LiveState{State: up.Status.State, Have: true, Name: s.worldName(id)}, sent); err != nil {
				return
			}
		case <-beat.C:
			if !s.stillSignedIn(r, opened) {
				return
			}
			if s.movedOn(r, id, found) {
				return
			}
			if err := out.comment(); err != nil {
				return
			}
		}
	}
}

// movedOn is true when the active world is no longer the one a strip
// stream follows, or cannot be read.
func (s *server) movedOn(r *http.Request, id string, found bool) bool {
	now, ok, err := s.store.ActiveWorld(r.Context())
	return err != nil || ok != found || now != id
}

// strip sends the strip's and the Server tab's state when it is not last,
// the HTML last sent, and returns what it sent.
func (l *liveStream) strip(st LiveState, last string) (string, error) {
	t, err := l.render.template(l.loc, ServerPage{})
	if err != nil {
		return last, err
	}
	var lamp, strip strings.Builder
	if err := t.ExecuteTemplate(&lamp, "nav-lamp", st); err != nil {
		return last, err
	}
	if err := t.ExecuteTemplate(&strip, "site-strip", st); err != nil {
		return last, err
	}
	data := `<div id="site-strip" hx-swap-oob="innerHTML">` + strip.String() + `</div>` +
		`<span id="nav-lamp" hx-swap-oob="innerHTML">` + lamp.String() + `</span>`
	if data == last {
		return last, nil
	}
	if err := l.event(stripEvent, data); err != nil {
		return last, err
	}
	return data, l.rc.Flush()
}
