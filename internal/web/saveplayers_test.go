package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/saveplayers"
	"github.com/toddawhittaker/foreman/internal/world"
)

// panelHTML renders the panel's body as the world page loads it.
func panelHTML(t *testing.T, loc i18n.Locale, p SavePlayersPanel) string {
	t.Helper()
	r, err := sharedRenderer()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := r.Fragment(&b, loc, p, "save-players-body"); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func viewOf(state string, players ...game.SavePlayer) game.SavePlayersView {
	return game.SavePlayersView{State: state, Players: players}
}

var testWorld = world.Summary{ID: "base", Name: "Base"}

// panelFor is panelOf with the view's Inexact set.
func panelFor(sum world.Summary, v game.SavePlayersView, inexact, hasSave, running bool, memory uint64) SavePlayersPanel {
	v.Inexact = inexact
	return panelOf(sum, v, hasSave, running, memory)
}

func mustHave(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("missing %q in:\n%s", w, body)
		}
	}
}

func mustNotHave(t *testing.T, body string, no ...string) {
	t.Helper()
	for _, w := range no {
		if strings.Contains(body, w) {
			t.Errorf("unexpected %q in:\n%s", w, body)
		}
	}
}

// onlyTheHeadingTakesFocus fails unless the one focusable target that is not
// a control is the panel's heading, which focus is moved to by script when
// the read button goes (DESIGN 8.12); nothing takes focus by itself.
func onlyTheHeadingTakesFocus(t *testing.T, body string) {
	t.Helper()
	mustHave(t, body, `<h2 id="save-players-heading" tabindex="-1">`)
	mustNotHave(t, body, "autofocus")
	if n := strings.Count(body, "tabindex"); n != 1 {
		t.Errorf("%d tabindex attributes, want only the heading's:\n%s", n, body)
	}
}

// SPEC 8.14: a read that worked lists every player with play time and last
// seen; time from before Foreman tracked the world says so; a player in the
// game now says online; "Read again" is always there.
func TestSavePlayersReadList(t *testing.T) {
	seen := time.Date(2026, 11, 20, 18, 30, 0, 0, time.UTC)
	v := viewOf(game.SavePlayersReady,
		game.SavePlayer{Name: "OrcScorpion", PlayTime: 276*time.Hour + 40*time.Minute, BeforeForeman: true},
		game.SavePlayer{Name: "Tracked", PlayTime: 95 * time.Minute, LastSeen: seen},
		game.SavePlayer{Name: "Here", PlayTime: 30 * time.Second, Online: true, LastSeen: seen})
	v.GameTime, v.GameTimeKnown = 301*time.Hour+5*time.Minute, true
	body := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0))
	mustHave(t, body, `<th scope="row" role="rowheader"><span translate="no">OrcScorpion</span>`, `id="save-players-table"`, "3 players in this save", "OrcScorpion", "276 h 40 min",
		"Played before Foreman tracked this world", "1 h 35 min", "0 min", "Online now", "Last seen", `datetime="2026-11-20T18:30:00Z"`,
		"Total play time of this save: 301 h 5 min", `id="save-players-read"`, "Read again", `action="/worlds/base/players/read"`, `hx-target="#save-players"`)
	mustNotHave(t, body, "of memory", "uses now", `id="save-players-inexact"`, `hx-trigger="every`)
	if strings.Count(body, "Played before Foreman tracked") != 1 {
		t.Errorf("the note belongs to the one player who played before:\n%s", body)
	}
}

// SPEC 8.14: a save nobody joined says so, and a one-player list is singular.
func TestSavePlayersNobodyAndOne(t *testing.T) {
	body := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady), false, true, false, 0))
	mustHave(t, body, "No one has joined this save.", "Read again")
	mustNotHave(t, body, "<table")
	one := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady, game.SavePlayer{Name: "Solo", PlayTime: time.Hour}), false, true, false, 0))
	mustHave(t, one, "1 player in this save")
}

// SPEC 8.14 (drift): a record that may have missed time says so, only when
// it is a read's list.
func TestSavePlayersInexact(t *testing.T) {
	body := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: time.Hour}), true, true, false, 0))
	mustHave(t, body, `id="save-players-inexact"`, "may be a little off", "Read again")
	for _, st := range []string{game.SavePlayersTrackedOnly, game.SavePlayersNone} {
		p := panelFor(testWorld, viewOf(st), true, true, false, 0)
		if p.ShowsInexact() {
			t.Errorf("state %q shows inexact", st)
		}
	}
}

// Decision 2026-11-29: a read that runs keeps the list it will replace, and
// with it the notes that list showed: inexact, the failed read's note and
// the "tracked since" line. Nothing above the list or under it goes.
func TestSavePlayersReadingKeepsTheListsNotes(t *testing.T) {
	since := time.Date(2026, 11, 20, 18, 30, 0, 0, time.UTC)
	inexact := viewOf(game.SavePlayersReading, game.SavePlayer{Name: "alice", PlayTime: time.Hour})
	inexact.GameTime, inexact.GameTimeKnown = 2*time.Hour, true
	body := panelHTML(t, i18n.English, panelFor(testWorld, inexact, true, true, false, 0))
	mustHave(t, body, `id="save-players-inexact"`, "may be a little off", `id="save-players-table"`, "Total play time of this save: 2 h 0 min", `id="save-players-status"`)

	failed := viewOf(game.SavePlayersReading, game.SavePlayer{Name: "alice", PlayTime: time.Hour})
	failed.Failure, failed.TrackedSince = saveplayers.ResultTimeout, since
	body = panelHTML(t, i18n.English, panelFor(testWorld, failed, false, true, false, 0))
	mustHave(t, body, `id="save-players-tracked"`, "the read took too long", "Foreman has tracked this world since", `datetime="2026-11-20T18:30:00Z"`, `id="save-players-status"`)
	mustNotHave(t, body, `id="save-players-inexact"`)

	// A failed read's list with nobody in it stays the same empty list.
	empty := viewOf(game.SavePlayersReading)
	empty.Failure, empty.TrackedSince = saveplayers.ResultTimeout, since
	body = panelHTML(t, i18n.English, panelFor(testWorld, empty, false, true, false, 0))
	mustHave(t, body, `id="save-players-tracked"`, "No one has joined this save.", "Until it is done, these are the last figures read.")
	mustNotHave(t, body, "to find its players")
}

// Decision 2026-11-29: the read button's row and the reading note that takes
// its place share one slot, the one not showing kept as hidden room, so the
// slot keeps one height and the list's next element does not move. The room
// has no ids and no controls; a running game's memory note keeps its room
// while a read runs. A first read has no list to keep, so no room.
func TestSavePlayersReadingNoteAndButtonShareOneSlot(t *testing.T) {
	asOf := time.Date(2026, 11, 22, 9, 15, 0, 0, time.UTC)
	ready := viewOf(game.SavePlayersReady, game.SavePlayer{Name: "alice", PlayTime: time.Hour})
	ready.Stale, ready.AsOf = true, asOf
	body := panelHTML(t, i18n.English, panelFor(testWorld, ready, false, true, true, 2<<30))
	mustHave(t, body, `<div class="slot" data-flip="read">`, `id="save-players-read"`,
		`<div class="slot__room" aria-hidden="true"><span class="working">`, "Until it is done, these are the last figures read.",
		`<p class="hint" id="save-players-memory" data-flip="memory">`)

	reading := ready
	reading.State = game.SavePlayersReading
	body = panelHTML(t, i18n.English, panelFor(testWorld, reading, false, true, true, 2<<30))
	room := body[strings.Index(body, `<div class="actions slot__room" aria-hidden="true">`):]
	mustHave(t, body, `<div class="slot" data-flip="read">`, `id="save-players-status"`, `<div class="actions slot__room" aria-hidden="true">`,
		`<p class="hint slot__room" aria-hidden="true" data-flip="memory">While a game runs`)
	mustHave(t, room, `<span class="button">Read again</span>`, ", from an older save.")
	mustNotHave(t, body, "<button", `id="save-players-read"`, `id="save-players-stale"`, `id="save-players-memory"`)

	first := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersNone), false, true, false, 0))
	mustHave(t, first, `id="save-players-read"`)
	mustNotHave(t, first, "slot__room")
}

// The read button is described by the notes beside and under it, by id.
func TestSavePlayersReadDescribedBy(t *testing.T) {
	for _, tc := range []struct {
		stale, running bool
		want           string
	}{
		{false, false, ""},
		{true, false, "save-players-stale"},
		{false, true, "save-players-memory"},
		{true, true, "save-players-stale save-players-memory"},
	} {
		p := SavePlayersPanel{Stale: tc.stale, Running: tc.running}
		if got := p.ReadDescribedBy(); got != tc.want {
			t.Errorf("stale %v, running %v: %q, want %q", tc.stale, tc.running, got, tc.want)
		}
	}
	body := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady), false, true, false, 0))
	mustNotHave(t, body, "aria-describedby")
}

// SPEC 8.14, 8.16: while a read runs there is no button and the panel asks
// again by itself. Nothing takes focus and nothing is a live region inside
// the swapped part: a focus or a status that every poll's swap brings back
// would be read out every 3 s.
func TestSavePlayersReading(t *testing.T) {
	p := panelFor(testWorld, viewOf(game.SavePlayersReading), false, true, false, 0)
	body := panelHTML(t, i18n.English, p)
	mustHave(t, body, "Reading the newest save", `hx-get="/worlds/base/players"`, `hx-trigger="every 3s"`, `hx-target="#save-players"`)
	mustNotHave(t, body, "<button", "<table", `role="status"`, "hx-swap-oob", "?started=1")
	onlyTheHeadingTakesFocus(t, body)
}

// A read the admin started is said once at its start and once at its end, in
// the live region outside the swapped part; the poll of such a read says so in
// its address.
func TestSavePlayersStartAndEndAreSaidInTheLiveRegion(t *testing.T) {
	p := panelFor(testWorld, viewOf(game.SavePlayersReading), false, true, false, 0)
	p.Started, p.Announce = true, i18n.M("saveplayers.announce.started")
	body := panelHTML(t, i18n.English, p)
	mustHave(t, body, `id="save-players-live" hx-swap-oob="innerHTML">Reading the newest save.</div>`, `hx-get="/worlds/base/players?started=1"`)
	onlyTheHeadingTakesFocus(t, body)

	ready := panelFor(testWorld, viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: time.Hour}), false, true, false, 0)
	ready.Announce = ready.endOfRead()
	mustHave(t, panelHTML(t, i18n.English, ready), `hx-swap-oob="innerHTML">The players of this save were read.</div>`)
	mustNotHave(t, panelHTML(t, i18n.English, ready), "?started=1")
	onlyTheHeadingTakesFocus(t, panelHTML(t, i18n.English, ready))

	failed := viewOf(game.SavePlayersTrackedOnly)
	failed.Failure = saveplayers.ResultTimeout
	tp := panelFor(testWorld, failed, false, true, false, 0)
	tp.Announce = tp.endOfRead()
	mustHave(t, panelHTML(t, i18n.English, tp), `hx-swap-oob="innerHTML">The save could not be read, because the read took too long`)
	if !panelFor(testWorld, viewOf(game.SavePlayersNone), false, true, false, 0).endOfRead().IsZero() {
		t.Error("an end with nothing to say said something")
	}
	// The page holds the region itself, once, outside the section the swaps fill.
	body = panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady), false, true, false, 0))
	mustNotHave(t, body, `id="save-players-live"`)
}

// SPEC 8.14, 8.16: every failure id has its own words, the tracked-since
// date shows, no seeded totals are invented, and the admin can read again.
func TestSavePlayersTrackedOnly(t *testing.T) {
	since := time.Date(2026, 11, 21, 10, 5, 0, 0, time.UTC)
	words := map[string]string{
		saveplayers.ResultImageMissing: "game image is not downloaded",
		saveplayers.ResultOutOfMemory:  "ran out of memory",
		saveplayers.ResultTimeout:      "took too long",
		saveplayers.ResultModsDiffer:   "are not this world",
		saveplayers.ResultSaveNewer:    "a newer game version made it",
		saveplayers.ResultBadOutput:    "no result Foreman can use",
		"something-new":                "The save could not be read.",
	}
	for id, want := range words {
		v := viewOf(game.SavePlayersTrackedOnly, game.SavePlayer{Name: "Seen", PlayTime: 10 * time.Minute, LastSeen: since})
		v.Failure, v.TrackedSince = id, since
		body := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0))
		mustHave(t, body, want, `id="save-players-tracked"`, "Foreman has tracked this world since", `datetime="2026-11-21T10:05:00Z"`,
			"Seen", "Read again")
		mustNotHave(t, body, "Played before Foreman")
	}
	// Nobody joined since tracking began.
	v := viewOf(game.SavePlayersTrackedOnly)
	v.Failure, v.TrackedSince = saveplayers.ResultModsDiffer, since
	mustHave(t, panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0)), "No one has joined this save.")
}

// SPEC 8.14, 8.16: a save nothing has read is offered a first read; a world
// with no save says there is nothing to read and offers no button; a game
// version that cannot be read says so and offers no button.
func TestSavePlayersNeverNoSaveUnsupported(t *testing.T) {
	never := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersNone), false, true, false, 0))
	mustHave(t, never, "has not read the players of the newest save", "Read players from the newest save")
	mustNotHave(t, never, "Read again", "<table")

	none := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersNone), false, false, false, 0))
	mustHave(t, none, "no save yet")
	mustNotHave(t, none, "<button")

	v := viewOf(game.SavePlayersNotSupported, game.SavePlayer{Name: "Seen", PlayTime: time.Hour})
	v.TrackedSince = time.Date(2026, 11, 21, 10, 5, 0, 0, time.UTC)
	un := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0))
	mustHave(t, un, "cannot be read from a save of this game version", "Foreman has tracked this world since", "Seen")
	mustNotHave(t, un, "<button")

	mustHave(t, panelHTML(t, i18n.English, panelFor(testWorld, viewOf(""), false, true, false, 0)), "cannot be shown right now")
}

// SPEC 8.14: while a game runs, the button says a read needs about as much
// memory as the game uses now, and shows that figure; stopped, it says
// nothing of memory.
func TestSavePlayersMemoryNote(t *testing.T) {
	v := viewOf(game.SavePlayersNone)
	run := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, true, 6_900_000_000))
	mustHave(t, run, `aria-describedby="save-players-memory"`, `id="save-players-memory"`,
		"as much memory as the game uses now: 6.9 GB", "Read players from the newest save")
	noFigure := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, true, 0))
	mustHave(t, noFigure, "as much memory as the game uses now.")
	mustNotHave(t, noFigure, " GB", " MB")
	stopped := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 6_900_000_000))
	mustNotHave(t, stopped, "memory", "aria-describedby")
	// Read again carries the note too.
	again := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady), false, true, true, 2_000_000_000))
	mustHave(t, again, "Read again", "2.0 GB")
}

// A refused click shows why, as an alert, above the list.
func TestSavePlayersRefused(t *testing.T) {
	p := panelFor(testWorld, viewOf(game.SavePlayersNone), false, true, false, 0)
	msg, ok := readError(game.ErrSaveCopyOutOfMemory)
	if !ok {
		t.Fatal("ErrSaveCopyOutOfMemory is not worded")
	}
	p.Refused = msg
	mustHave(t, panelHTML(t, i18n.English, p), `role="alert"`, "The players were not read.", "ran out of memory")
	if _, ok := readError(game.ErrNotRunning); ok {
		t.Error("an error that is not the read's own was worded as one")
	}
}

// SPEC 8.14: a player's name is the player's own text, never markup.
func TestSavePlayersNameIsEscaped(t *testing.T) {
	body := panelHTML(t, i18n.English, panelFor(testWorld, viewOf(game.SavePlayersReady,
		game.SavePlayer{Name: `<script>alert(1)</script>`, PlayTime: time.Hour}), false, true, false, 0))
	mustNotHave(t, body, "<script>")
	mustHave(t, body, "&lt;script&gt;")
}

// SPEC 22: every language words every state without a missing key, and the
// plural of the count follows the language.
func TestSavePlayersInEveryLanguage(t *testing.T) {
	seen := time.Date(2026, 11, 20, 18, 30, 0, 0, time.UTC)
	views := []game.SavePlayersView{
		viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: 3 * time.Hour, BeforeForeman: true},
			game.SavePlayer{Name: "B", PlayTime: time.Minute, LastSeen: seen}, game.SavePlayer{Name: "C", PlayTime: time.Hour, Online: true}),
		viewOf(game.SavePlayersReading), viewOf(game.SavePlayersNone), viewOf(game.SavePlayersNotSupported),
		{State: game.SavePlayersTrackedOnly, Failure: saveplayers.ResultTimeout, TrackedSince: seen},
	}
	for _, loc := range i18n.Languages {
		for _, v := range views {
			p := panelFor(testWorld, v, true, true, true, 3_000_000_000)
			p.Refused = failureWords(saveplayers.ResultBadOutput)
			body := panelHTML(t, loc.Tag, p)
			if strings.Contains(body, "saveplayers.") || strings.Contains(body, "common.") {
				t.Errorf("%s %s: a key shows as text:\n%s", loc.Tag, v.State, body)
			}
		}
	}
}

// SPEC 8.14: the world page renders the panel with the page, so it works
// without script: the heading and the content, with no request for them. With no game
// on this Foreman the page has no panel.
func TestWorldPageRendersThePlayersPanel(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	page := g.get(worldPath(id))
	mustHave(t, page, `<div id="save-players-live" class="visually-hidden" role="status"></div>`, `<section class="panel" id="save-players"`, `id="save-players-heading"`, "Players in this save")
	mustNotHave(t, page, `hx-get="/worlds/`+id+`/players"`)

	hn := newHarness(t, nil)
	c := hn.signIn()
	none := hn.seedSnapshotWorld()
	mustNotHave(t, hn.get(worldPath(none), withCookie(c)).Body.String(), `id="save-players"`, "Players in this save")
}

// SPEC 8.14: the panel and its button are the signed-in admin's; without a
// game on this Foreman the panel says so and the button is not there.
func TestSavePlayersHandlers(t *testing.T) {
	hn := newHarness(t, nil)
	id := hn.seedSnapshotWorld()
	hx := withHeader("HX-Request", "true")

	// An htmx request that is signed out is sent to sign in, and sees nothing.
	for _, rec := range []*httptest.ResponseRecorder{hn.get(playersPath(id), hx), hn.post(playersReadPath(id), url.Values{}, hx)} {
		if rec.Header().Get("HX-Redirect") == "" || strings.Contains(rec.Body.String(), "save-players") {
			t.Errorf("signed out: %d %v\n%s", rec.Code, rec.Header(), rec.Body)
		}
	}

	c := hn.signIn()
	rec := hn.get(playersPath(id), withCookie(c), hx)
	if rec.Code != http.StatusOK {
		t.Fatalf("panel: %d\n%s", rec.Code, rec.Body)
	}
	mustHave(t, rec.Body.String(), `id="save-players-heading"`, "cannot be shown right now")
	mustNotHave(t, rec.Body.String(), "<button", "<html")

	if rec := hn.get(playersPath(id), withCookie(c)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != worldPath(id)+"#save-players" {
		t.Errorf("without script: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := hn.get(playersPath("nope"), withCookie(c), hx); rec.Code != http.StatusNotFound {
		t.Errorf("unknown world: %d", rec.Code)
	}
	if rec := hn.post(playersReadPath("nope"), url.Values{}, withCookie(c), hx); rec.Code != http.StatusNotFound {
		t.Errorf("read of an unknown world: %d", rec.Code)
	}
	// No game on this Foreman: nothing to read with.
	if rec := hn.post(playersReadPath(id), url.Values{}, withCookie(c), hx); rec.Code != http.StatusNotFound {
		t.Errorf("read without a game: %d", rec.Code)
	}
}

// playTime says hours and minutes, and never a negative time.
func TestPlayTime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0 min", 59 * time.Second: "0 min", 90 * time.Minute: "1 h 30 min",
		276*time.Hour + 40*time.Minute: "276 h 40 min", -time.Hour: "0 min",
	} {
		if got := i18n.English.Format(playTime(d)); got != want {
			t.Errorf("playTime(%v) = %q, want %q", d, got, want)
		}
	}
}

// SPEC 16.3: a running world's panel asks again every 5 s with the version
// it shows; a stopped world's does not.
func TestSavePlayersLivePollAttribute(t *testing.T) {
	v := viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: time.Hour})
	live := panelFor(testWorld, v, false, true, true, 0)
	live.Live = true
	body := panelHTML(t, i18n.English, live)
	mustHave(t, body, `hx-trigger="every 5s"`, `hx-get="/worlds/base/players?v=`+live.Version()+`"`)
	mustNotHave(t, body, "hx-swap-oob", `role="status"`)

	mustNotHave(t, panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0)), "hx-trigger")

	other := v
	other.Players = append([]game.SavePlayer{}, v.Players...)
	other.Players[0].Online = true
	if panelFor(testWorld, other, false, true, true, 0).Version() == live.Version() {
		t.Error("a player coming online did not change the version")
	}
}

// SPEC 16.3: a poll that finds the same list gets 204 and no swap; a join
// or a leave is a new version, and a read in progress is never "unchanged".
func TestSavePlayersUnchangedSince(t *testing.T) {
	before := panelFor(testWorld, viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: time.Hour}), false, true, true, 0)
	v := before.Version()
	if !before.unchangedSince(v) || before.unchangedSince("") || before.unchangedSince("other") {
		t.Error("the same version is unchanged, and nothing else is")
	}
	joined := panelFor(testWorld, viewOf(game.SavePlayersReady, game.SavePlayer{Name: "A", PlayTime: time.Hour},
		game.SavePlayer{Name: "bob", Online: true}), false, true, true, 0)
	if joined.unchangedSince(v) {
		t.Error("a join was called unchanged")
	}
	if p := panelFor(testWorld, viewOf(game.SavePlayersReading), false, true, true, 0); p.unchangedSince(p.Version()) {
		t.Error("a read in progress was called unchanged")
	}
}

// Decision 2026-11-29: a list from an older save than the one that loads
// still shows, with its total, and says beside the read button the moment it
// is true for; the button is described by that note. A list that matches
// says nothing of the kind.
func TestSavePlayersStaleListShowsWithItsNote(t *testing.T) {
	asOf := time.Date(2026, 11, 22, 9, 15, 0, 0, time.UTC)
	v := viewOf(game.SavePlayersReady, game.SavePlayer{Name: "alice", PlayTime: 5 * time.Hour})
	v.Stale, v.AsOf, v.GameTime, v.GameTimeKnown = true, asOf, 12*time.Hour, true
	body := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0))
	mustHave(t, body, `id="save-players-table"`, "alice", "5 h 0 min", "Total play time of this save: 12 h 0 min",
		`id="save-players-read"`, `aria-describedby="save-players-stale"`, `<span class="hint" id="save-players-stale">As of `,
		`datetime="2026-11-22T09:15:00Z"`, ", from an older save.")
	// Beside the button: in the same actions row, after it.
	if i, j := strings.Index(body, `id="save-players-read"`), strings.Index(body, `id="save-players-stale"`); j < i || strings.Contains(body[i:j], "</div>") {
		t.Errorf("the stale note is not beside the read button:\n%s", body)
	}
	running := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, true, 2<<30))
	mustHave(t, running, `aria-describedby="save-players-stale save-players-memory"`)
	v.Stale = false
	mustNotHave(t, panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0)), "save-players-stale", "older save")
}

// Decision 2026-11-29: while a read runs, the list it will replace stays,
// and the reading note takes the read button's place; the panel still polls.
func TestSavePlayersReadingKeepsTheList(t *testing.T) {
	v := viewOf(game.SavePlayersReading, game.SavePlayer{Name: "alice", PlayTime: 5 * time.Hour})
	v.Stale, v.AsOf = true, time.Date(2026, 11, 22, 9, 15, 0, 0, time.UTC)
	body := panelHTML(t, i18n.English, panelFor(testWorld, v, false, true, false, 0))
	mustHave(t, body, `id="save-players-table"`, "alice", `id="save-players-status"`,
		"Reading the newest save. Until it is done, these are the last figures read.", `hx-trigger="every 3s"`)
	mustNotHave(t, body, "<button", `id="save-players-stale"`, "to find its players")
	// The older-save note is only the hidden room of the row the note replaced.
	if i := strings.Index(body, "older save"); i < strings.Index(body, `class="actions slot__room" aria-hidden="true"`) {
		t.Errorf("the older-save note shows while the read runs:\n%s", body)
	}
	if strings.Index(body, `id="save-players-status"`) < strings.Index(body, `id="save-players-table"`) {
		t.Errorf("the reading note moved the list down:\n%s", body)
	}
}
