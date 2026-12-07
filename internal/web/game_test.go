package web

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

const image21 = "factoriotools/factorio:2.1.24"

// gameRig is a signed-in harness whose server control runs against the
// fake game.
type gameRig struct {
	*liveServer
	fake   *fakegame.Game
	ctrl   *game.Controller
	cookie *http.Cookie
}

// newGameRig makes a live server with a controller on the fake game, whose
// images are the ones given, and signs alice in.
func newGameRig(t *testing.T, images ...string) *gameRig {
	t.Helper()
	fake := fakegame.New(t, fakegame.Config{Images: images})
	return newGameRigOn(t, fake.Host(), fake)
}

func newGameRigOn(t *testing.T, dockerHost string, fake *fakegame.Game) *gameRig {
	t.Helper()
	rig := &gameRig{fake: fake}
	makeGame := func(worlds *world.Manager, st *store.Store) *game.Controller {
		dc, err := docker.New(dockerHost)
		if err != nil {
			t.Fatal(err)
		}
		c, err := game.New(game.Config{
			Docker: dc, Worlds: worlds, Audit: st, Switches: st,
			HostDataDir: filepath.Dir(worlds.Dirs().Worlds), GameUID: 845, GameGID: 845,
			Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			// A page view would read the fixture save's players by itself
			// (SPEC 8.14) and hold the world's lock while the test acts.
			NoAutoPlayersRead: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { c.Run(ctx); close(done) }()
		t.Cleanup(func() { cancel(); <-done })
		rig.ctrl = c
		return c
	}
	hn := newHarnessWith(t, nil, makeGame)
	ts := newLiveServerFor(t, hn) // long requests need a real connection
	rig.liveServer = ts
	rig.cookie = hn.signIn()
	return rig
}

// newWorld makes an active 2.1 world without Space Age holding the
// fixture save.
func (g *gameRig) newWorld(name, fixture string, spaceAge bool) string {
	g.t.Helper()
	id, err := g.worlds.Create(context.Background(), name, "2.1.24", spaceAge)
	if err != nil {
		g.t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "savefile", "testdata", fixture)) //nolint:gosec // a fixed test fixture
	if err != nil {
		g.t.Fatal(err)
	}
	p := filepath.Join(g.worlds.Dirs().Worlds, id, world.SavesDir, "base.zip")
	if err := os.WriteFile(p, b, 0o600); err != nil { //nolint:gosec // a test temp folder
		g.t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p, at, at); err != nil {
		g.t.Fatal(err)
	}
	return id
}

func (g *gameRig) get(path string) string {
	g.t.Helper()
	return g.harness.get(path, withCookie(g.cookie)).Body.String()
}

func (g *gameRig) post(path string, form url.Values) reply {
	g.t.Helper()
	return g.do(http.MethodPost, path, form, http.Header{"Cookie": {g.cookie.String()}})
}

// waitPage polls the server page until it holds every text.
func (g *gameRig) waitPage(texts ...string) string {
	g.t.Helper()
	var body string
	deadline := time.Now().Add(10 * time.Second)
	for {
		body = g.get(PathServer)
		ok := true
		for _, s := range texts {
			ok = ok && strings.Contains(body, s)
		}
		if ok {
			return body
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("the server page never showed %q:\n%s", texts, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (g *gameRig) wantRedirectHome(rep reply) {
	g.t.Helper()
	g.wantRedirectTo(PathServerResult, rep)
}

func (g *gameRig) wantRedirectTo(path string, rep reply) {
	g.t.Helper()
	if rep.StatusCode != http.StatusSeeOther || rep.Header.Get("Location") != path {
		g.t.Fatalf("got %d to %q, want 303 to %s\n%s", rep.StatusCode, rep.Header.Get("Location"), path, rep.body)
	}
}

func (g *gameRig) audit() []store.AuditEntry {
	g.t.Helper()
	list, err := g.store.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	if err != nil {
		g.t.Fatal(err)
	}
	return list
}

func (g *gameRig) commands(id string) []string {
	for _, c := range g.fake.State().Containers {
		if c.Name == game.ContainerName(id) {
			return c.Commands
		}
	}
	return nil
}

const running = `<span class="state state--running visually-hidden">Running</span>`
const stopped = `<span class="state state--stopped visually-hidden">Stopped</span>`

// SPEC 7.1 to 7.3, 7.5, 7.6: the page shows the state, starts the active
// world in the background and stops it gracefully; each action names the
// signed-in user in the audit log.
func TestServerPageStartsAndStops(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)

	body := g.waitPage(stopped, "Start server")
	if strings.Contains(body, "Stop server") || strings.Contains(body, "Force stop") {
		t.Errorf("a stopped game offers a stop:\n%s", body)
	}
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	body = g.waitPage(running, "Stop server", "Restart server", "Force stop", "Nobody is online.")
	if strings.Contains(body, ">Start server<") {
		t.Error("a running game offers a start")
	}

	if err := g.fake.Join(game.ContainerName(id), "bob"); err != nil {
		t.Fatal(err)
	}
	// An online player's name opens their actions (DESIGN 8.12).
	g.waitPage(`<summary id="ps-bob"><span class="player-actions__name" translate="no">bob</span>`)

	form := g.get(gamePath(id, "stop"))
	// One control for the warning: the seconds field, where 0 means none
	// (SPEC 7.6). The form names who is online.
	if !strings.Contains(form, `name="countdown"`) || !strings.Contains(form, `value="60"`) || strings.Contains(form, `type="checkbox"`) ||
		!strings.Contains(form, "1 player online: bob.") {
		t.Errorf("stop form:\n%s", form)
	}
	g.wantRedirectHome(g.post(gamePath(id, "stop"), url.Values{"countdown": {"1"}}))
	g.waitPage(stopped)
	if cmds := g.commands(id); !slices.Contains(cmds, "/server-save") || !slices.ContainsFunc(cmds, func(c string) bool {
		return strings.HasPrefix(c, "The server will save and stop in 1 second")
	}) {
		t.Errorf("RCON commands %q: want a warning and a save", cmds)
	}

	var actions []string
	for _, e := range g.audit() {
		if e.Username != "alice" || e.WorldID != id {
			t.Errorf("audit entry %+v is not alice's on %s", e, id)
		}
		actions = append(actions, e.Action)
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{game.AuditStart, game.AuditStop}) {
		t.Errorf("audit actions %q", actions)
	}
}

// SPEC 7.4, 17.5: a refused start lists each problem and, when every one
// allows it, the refusal box is the confirmation: it names the snapshot
// taken first and how to undo, and its button starts at once.
func TestStartAnyway(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-space-age-testmod.zip", true)

	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	body := g.waitPage("the save that would load does not match the world", "foreman-test", "Start anyway")
	for _, want := range []string{`&#34;Before start anyway&#34;`, "restore that snapshot from the Snapshots page",
		`<form method="post" action="/worlds/` + id + `/start" class="actions">`, `name="anyway" value="1"`, "Refused"} {
		if !strings.Contains(body, want) {
			t.Errorf("refusal box lacks %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"Fix the world first", "Try to start again", "/start-anyway"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("page offers start anyway but has %q:\n%s", unwanted, body)
		}
	}
	// A box that no longer matches is refused, and the page says so.
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{"anyway": {"1"}, "seen": {"stale"}}))
	body = g.waitPage("changed since the page showed it")
	if list, _ := g.worlds.Snapshots(id); len(list) != 0 {
		t.Errorf("a stale start anyway took snapshots: %+v", list)
	}
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{"anyway": {"1"}, "seen": {seenIn(t, body)}}))
	g.waitPage(running)
	list, err := g.worlds.Snapshots(id)
	if err != nil || len(list) != 1 || list[0].Label != game.LabelStartAnyway {
		t.Errorf("snapshots %+v, %v: want one labelled %q", list, err, game.LabelStartAnyway)
	}
}

// SPEC 3.7: Start never downloads the image; the page offers the download
// as its own action.
func TestImageMissingOffersDownload(t *testing.T) {
	g := newGameRig(t)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)

	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage("game image for this world", "Download game image")
	g.wantRedirectHome(g.post(gamePath(id, "pull-image"), url.Values{}))
	g.waitPage(stopped, "Start server")
	if strings.Contains(g.get(PathServer), "Download game image") {
		t.Error("the download is still offered after it worked")
	}
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
}

// SPEC 7.6: the countdown is 0 to 600 seconds; anything else is refused
// with the field's error, and nothing is stopped.
func TestStopCountdownIsChecked(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	for _, v := range []string{"abc", "-1", "601", "1.5"} {
		rep := g.post(gamePath(id, "stop"), url.Values{"countdown": {v}})
		if rep.StatusCode != http.StatusBadRequest || !strings.Contains(rep.body, "Enter a whole number of seconds from 0 to 600") {
			t.Errorf("countdown %q: %d", v, rep.StatusCode)
		}
	}
	if len(g.audit()) != 0 {
		t.Errorf("a refused countdown reached the controller: %+v", g.audit())
	}
}

func TestReadCountdown(t *testing.T) {
	s := newHarness(t, nil).generalServer()
	cases := []struct {
		form url.Values
		want game.StopOptions
		bad  bool
	}{
		{url.Values{}, game.StopOptions{Countdown: game.StopCountdown}, false},
		{url.Values{"countdown": {" 90 "}}, game.StopOptions{Countdown: 90 * time.Second}, false},
		{url.Values{"countdown": {"0"}}, game.StopOptions{}, false},
		{url.Values{"countdown": {"600"}}, game.StopOptions{Countdown: 10 * time.Minute}, false},
		// The checkbox is gone; 0 is the one way to skip the warning (SPEC 7.6).
		{url.Values{"countdown": {"30"}, "no_countdown": {"on"}}, game.StopOptions{Countdown: 30 * time.Second}, false},
		{url.Values{"countdown": {"x"}}, game.StopOptions{}, true},
		{url.Values{"countdown": {"601"}}, game.StopOptions{}, true},
	}
	for _, c := range cases {
		r, _ := http.NewRequest(http.MethodPost, "/", strings.NewReader(c.form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		form, got := s.readCountdown(r)
		if got != c.want || !form.CountdownError.IsZero() != c.bad {
			t.Errorf("%v: got %+v, error %q", c.form, got, form.CountdownError)
		}
	}
}

// SPEC 7.3: only the active world starts.
func TestOnlyTheActiveWorldStarts(t *testing.T) {
	g := newGameRig(t, image21)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	other := g.newWorld("Other", "2.1.24-no-space-age.zip", false)
	for _, action := range []string{"start", "restart"} {
		if rep := g.post(gamePath(other, action), url.Values{}); rep.StatusCode != http.StatusConflict {
			t.Errorf("%s of an inactive world: %d", action, rep.StatusCode)
		}
	}
	if len(g.audit()) != 0 {
		t.Error("an inactive world's start reached the controller")
	}
}

// SPEC 7.7: a forced stop has its own confirmation that says progress
// since the last save is lost.
func TestForceStop(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	if form := g.get(gamePath(id, "force-stop")); !strings.Contains(form, "Lose all progress since the last save") {
		t.Errorf("confirmation:\n%s", form)
	}
	g.wantRedirectHome(g.post(gamePath(id, "force-stop"), url.Values{}))
	g.waitPage(stopped)
	if slices.Contains(g.commands(id), "/server-save") {
		t.Error("a forced stop saved")
	}
}

// SPEC 7.1: with Docker unreachable the page still renders, says Unknown and
// why, and offers no action; a snapshot is refused in plain words.
func TestDockerUnreachable(t *testing.T) {
	g := newGameRigOn(t, "unix://"+filepath.Join(t.TempDir(), "no.sock"), nil)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	body := g.waitPage(`state--unknown">Unknown</span>`, "Foreman cannot reach Docker")
	for _, offer := range []string{"Start server", "Stop server", "Force stop"} {
		if strings.Contains(body, offer) {
			t.Errorf("Unknown offers %q", offer)
		}
	}
	rep := g.post(snapshotsPath(id), url.Values{})
	if rep.StatusCode != http.StatusServiceUnavailable || !strings.Contains(rep.body, "Foreman cannot reach Docker at") {
		t.Errorf("snapshot with Docker unreachable: %d\n%s", rep.StatusCode, rep.body)
	}
	if list, _ := g.worlds.Snapshots(id); len(list) != 0 {
		t.Error("a snapshot was taken without knowing whether the game runs")
	}
}

// SPEC 6.10: a snapshot of a running world saves the game first.
func TestRunningSnapshotSavesFirst(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	rep := g.post(snapshotsPath(id), url.Values{"label": {"Live"}})
	if rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("snapshot: %d\n%s", rep.StatusCode, rep.body)
	}
	if !slices.Contains(g.commands(id), "/server-save") {
		t.Error("the game was not saved before the snapshot")
	}
}

// SPEC 6.5: restoring a running world offers the countdown, stops the game,
// restores, starts it again, and names the undo.
func TestRestoreRunningWorld(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	snap, err := g.worlds.TakeSnapshot(id, "First", "alice")
	if err != nil {
		t.Fatal(err)
	}
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)

	form := g.get(restorePath(id, snap.Name))
	if !strings.Contains(form, `name="countdown"`) || !strings.Contains(form, "Start the game again") {
		t.Errorf("restore confirmation of a running world:\n%s", form)
	}
	g.wantRedirectHome(g.post(restorePath(id, snap.Name), url.Values{"countdown": {"0"}}))
	g.waitPage(running, "The world is restored.")
	list, _ := g.worlds.Snapshots(id)
	if len(list) != 2 || list[0].Reason != world.ReasonBeforeRestore {
		t.Errorf("snapshots after restore %+v", list)
	}
}

// crashLoopStopHeld starts the world's game, makes it crash-loop, and waits
// until Foreman's crash-loop stop has held, so no container is up.
func (g *gameRig) crashLoopStopHeld(id string) {
	g.t.Helper()
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	g.fake.SetCrashLoop(game.ContainerName(id), true)
	for deadline := time.Now().Add(20 * time.Second); g.ctrl.Status(id).State != game.StateCrashLooping || g.ctrl.ContainerUp(id); {
		if time.Now().After(deadline) {
			g.t.Fatalf("the crash-loop stop never held: state %s", g.ctrl.Status(id).State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// SPEC 6.5, 8.9, 19.3: once Foreman's crash-loop stop has held no container
// is up, so the restore confirmation does not treat the world as running: it
// asks for no countdown. The world is the active one, and the restore
// starts it again, so the page says so.
func TestRestoreAfterACrashLoopStopHeldIsNotRunning(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	snap, err := g.worlds.TakeSnapshot(id, "First", "alice")
	if err != nil {
		t.Fatal(err)
	}
	g.crashLoopStopHeld(id)
	form := g.get(restorePath(id, snap.Name))
	if strings.Contains(form, `name="countdown"`) || strings.Contains(form, "First, stop the game") {
		t.Errorf("restore confirmation of a world whose crash-loop stop held treats it as running:\n%s", form)
	}
	if !strings.Contains(form, "Start the game again") {
		t.Errorf("restore confirmation of the crash-looped active world does not say it starts again:\n%s", form)
	}
}

// SPEC 6.5, 8.9: a stopped world that did not crash-loop is not started by a
// restore, so its confirmation does not say so.
func TestRestoreOfAStoppedWorldSaysNothingOfStarting(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	snap, err := g.worlds.TakeSnapshot(id, "First", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if form := g.get(restorePath(id, snap.Name)); strings.Contains(form, "Start the game again") {
		t.Errorf("restore confirmation of a stopped world says it starts:\n%s", form)
	}
}

// SPEC 5.3, 6.5: a crash-looped world a switch left behind is not the active
// world, so a restore leaves it stopped and the page does not say otherwise.
func TestRestoreOfACrashLoopedWorldLeftByASwitchSaysNothingOfStarting(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	other := g.newWorld("Other", "2.1.24-no-space-age.zip", false)
	snap, err := g.worlds.TakeSnapshot(id, "First", "alice")
	if err != nil {
		t.Fatal(err)
	}
	g.crashLoopStopHeld(id)
	if err := g.ctrl.Switch(context.Background(), id, other, game.Actor{Username: "alice"}, game.StopOptions{}, game.StartOptions{}, false); err != nil {
		t.Fatal(err)
	}
	if sum, err := g.worlds.Get(context.Background(), id); err != nil || sum.Active {
		t.Fatalf("the switch did not leave %s inactive: %+v, %v", id, sum, err)
	}
	if form := g.get(restorePath(id, snap.Name)); strings.Contains(form, "Start the game again") {
		t.Errorf("restore confirmation of a world a switch left behind says it starts:\n%s", form)
	}
}

// SPEC 17.7: restoring the stopped active world leaves its result on the
// Server page, with the undo button.
func TestRestoreStoppedActiveWorldShowsOnServerPage(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	snap, err := g.worlds.TakeSnapshot(id, "First", "alice")
	if err != nil {
		t.Fatal(err)
	}
	g.waitPage(stopped)
	g.wantRedirectHome(g.post(restorePath(id, snap.Name), url.Values{}))
	g.waitPage("The world is restored.", "Undo this restore")
}

// openEvents opens the world's event stream. The caller closes the body.
func (g *gameRig) openEvents(id string, cookie bool) *http.Response {
	g.t.Helper()
	req, err := http.NewRequestWithContext(g.t.Context(), http.MethodGet, g.url+gamePath(id, "events"), nil)
	if err != nil {
		g.t.Fatal(err)
	}
	if cookie {
		req.AddCookie(g.cookie)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp
}

// readEvent reads one event's name and data.
func readEvent(t *testing.T, r *bufio.Reader) (name, data string, err error) {
	t.Helper()
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return "", "", err
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "" && name != "":
			return name, strings.Join(lines, "\n"), nil
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			lines = append(lines, strings.TrimPrefix(line, "data: "))
		}
	}
}

// SPEC 16.3, DESIGN 7.5: the stream sends every region at once, then each
// change, with a sentence for the announcer when the state moves. It ends
// at Close, and refuses anyone not signed in.
func TestEventsStream(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	// A second world, so the switch panel has something to send at once.
	g.newWorld("Other", "2.1.24-no-space-age.zip", false)

	anon := g.openEvents(id, false)
	_ = anon.Body.Close()
	if anon.StatusCode != http.StatusSeeOther {
		t.Errorf("anonymous stream: %d", anon.StatusCode)
	}

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	seen := map[string]bool{}
	for len(seen) < len(liveRegions) {
		name, data, err := readEvent(t, r)
		if err != nil {
			t.Fatal(err)
		}
		seen[name] = true
		if name == "facts" && !strings.Contains(data, "Stopped") {
			t.Errorf("first facts: %s", data)
		}
	}

	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	for {
		name, data, err := readEvent(t, r)
		if err != nil {
			t.Fatalf("stream ended before the game ran: %v", err)
		}
		if name == "announce" && strings.Contains(data, `<div hx-swap-oob="innerHTML:#announcer">Server is now running</div>`) {
			break
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := readEvent(t, r); err != nil {
				return
			}
		}
	}()
	g.harness.h.(*Handler).Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the stream")
	}
}

// With server control, setup and sign-in land on the Server page; without
// it (TestSetupCreatesAdminAndSignsIn) they land on the world list.
func TestSignInLandsOnTheServerPage(t *testing.T) {
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}})
	hn := newHarnessWith(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		c, _ := startController(t, fake.Host(), worlds, st, io.Discard)
		return c
	})
	hn.wantRedirect(hn.post(PathSetup, url.Values{"username": {"alice"}, "password": {testPassword}, "confirm": {testPassword}}), PathServer)
	hn.wantRedirect(hn.post(PathSignIn, signInForm("alice", testPassword)), PathServer)
}

func TestDurationText(t *testing.T) {
	cases := map[time.Duration]string{
		0:                                 "less than 1 min",
		59 * time.Second:                  "less than 1 min",
		12 * time.Minute:                  "12 min",
		3*time.Hour + 12*time.Minute:      "3 h 12 min",
		50*time.Hour + 30*time.Minute:     "2 d 2 h",
		3*time.Hour + 12*time.Minute + 59: "3 h 12 min",
	}
	for d, want := range cases {
		if got := english(durationText(d)); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
	if got := durationISO(3*time.Hour + 12*time.Minute); got != "PT3H12M" {
		t.Errorf("ISO %q", got)
	}
}

// seenIn returns the fingerprint the refusal box's form sends.
func seenIn(t *testing.T, body string) string {
	t.Helper()
	m := regexp.MustCompile(`name="seen" value="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no fingerprint in the box:\n%s", body)
	}
	return html.UnescapeString(m[1])
}

// An action that shutdown cancels is not a server fault, but any other
// unexplained failure still is.
func TestFinishLogsOnlyRealFailures(t *testing.T) {
	hn := newHarness(t, nil)
	s := &server{cfg: hn.cfg, log: hn.slog, render: mustRenderer(t)}

	res := s.finish("base", "stop", fmt.Errorf("stop the server: %w", context.Canceled))
	if hn.logs.String() != "" {
		t.Errorf("a cancelled action was logged:\n%s", hn.logs.String())
	}
	if res.Err == nil {
		t.Error("the cancelled action lost its error")
	}

	s.finish("base", "stop", errors.New("docker gone"))
	lines := logLines(t, hn)
	if len(lines) != 1 || lines[0]["level"] != "ERROR" {
		t.Errorf("a real failure was not logged as an error: %v", lines)
	}
}

// SPEC 7.11, 17.7: the page the server builds names the chosen older save,
// and says nothing once the newest is chosen again.
func TestServerPageNamesTheOlderSaveThatLoadsNext(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	newer := filepath.Join(g.worlds.Dirs().Worlds, id, world.SavesDir, "newer.zip")
	if err := os.WriteFile(newer, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if body := g.waitPage(stopped); strings.Contains(body, "Loads next") {
		t.Errorf("no choice, yet the page names a save:\n%s", body)
	}
	if err := g.worlds.SetLoadSave(id, "base.zip"); err != nil {
		t.Fatal(err)
	}
	g.waitPage(stopped, `<dt>Loads next</dt><dd><a class="button button--quiet" href="/worlds/`+id+`/saves" id="act-loads-next">base.zip`)
	if err := g.worlds.SetLoadSave(id, ""); err != nil {
		t.Fatal(err)
	}
	if body := g.waitPage(stopped); strings.Contains(body, "Loads next") {
		t.Errorf("the newest chosen again, yet the page names a save:\n%s", body)
	}
}

// SPEC 6.1, 16.3: a snapshot taken while the Server page is open, as a mod
// install takes one before it writes, shows in the page's snapshot card
// once the operation ends, with no reload. The page's own action stores a
// task result; a scheduled restart or an API action calls the controller
// directly and stores none, so only the operation's end can say so.
func TestSnapshotCardFollowsAnEndedOperation(t *testing.T) {
	for name, end := range map[string]func(g *gameRig, id string){
		"with a task result": func(g *gameRig, id string) {
			g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
		},
		"without a task result": func(g *gameRig, id string) {
			if err := g.ctrl.Start(context.Background(), id, game.Actor{Username: "alice"}, game.StartOptions{}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) { snapshotCardFollows(t, end) })
	}
}

func snapshotCardFollows(t *testing.T, end func(g *gameRig, id string)) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.waitPage(stopped, "No snapshots yet")

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	for seen := map[string]bool{}; len(seen) < len(liveRegions); {
		name, _, err := readEvent(t, r)
		if err != nil {
			t.Fatal(err)
		}
		seen[name] = true
	}
	// Written after the page read its list, the way an install's snapshot is.
	if _, err := g.worlds.TakeSnapshot(id, "Taken meanwhile", "alice"); err != nil {
		t.Fatal(err)
	}
	end(g, id)
	got := make(chan string, 1)
	go func() {
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				return
			}
			if name == "snaps" && strings.Contains(data, "Taken meanwhile") {
				got <- data
				return
			}
		}
	}()
	select {
	case data := <-got:
		if strings.Contains(data, "No snapshots yet") {
			t.Errorf("the card still says there are none:\n%s", data)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the snapshot card never showed the new snapshot")
	}
}

// The Snapshots page takes and deletes a snapshot inline, with no task, so
// the open Server page's snapshot card has to follow on its own, with no
// reload (SPEC 6.1, 6.3, 6.12, 16.3, 17.7).
func TestSnapshotCardFollowsAnInlineTakeAndDelete(t *testing.T) {
	t.Run("a take", func(t *testing.T) {
		g := newGameRig(t, image21)
		id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
		g.waitPage(stopped, "No snapshots yet")
		resp, r := g.eventsAfterRegions(t, id)
		defer func() { _ = resp.Body.Close() }()
		g.wantRedirectToPrefix(g.post(snapshotsPath(id), url.Values{"label": {"Taken by hand"}}), snapshotsPath(id)+"?taken=")
		data := snapsEventWhere(t, r, func(d string) bool { return strings.Contains(d, "Taken by hand") })
		if strings.Contains(data, "No snapshots yet") {
			t.Errorf("the card still says there are none:\n%s", data)
		}
	})
	t.Run("a delete", func(t *testing.T) {
		g := newGameRig(t, image21)
		id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
		snap, err := g.worlds.TakeSnapshot(id, "Doomed", "alice")
		if err != nil {
			t.Fatal(err)
		}
		g.waitPage(stopped, "Doomed")
		resp, r := g.eventsAfterRegions(t, id)
		defer func() { _ = resp.Body.Close() }()
		g.wantRedirectToPrefix(g.post(snapshotDeletePath(id, snap.Name), url.Values{}), snapshotsPath(id)+"?deleted=")
		data := snapsEventWhere(t, r, func(d string) bool { return !strings.Contains(d, "Doomed") })
		if !strings.Contains(data, "No snapshots yet") {
			t.Errorf("the card still lists the deleted snapshot:\n%s", data)
		}
	})
	// Saving settings takes the automatic "Before settings change" snapshot.
	t.Run("a settings save", func(t *testing.T) {
		g := newGameRig(t, image21)
		id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
		g.writeConfig(id, world.ServerSettingsFile, `{"name": "Old"}`)
		g.waitPage(stopped, "No snapshots yet")
		resp, r := g.eventsAfterRegions(t, id)
		defer func() { _ = resp.Body.Close() }()
		path := settingsPath(id)
		rep := g.post(path, url.Values{"name": {"New"}, "description": {""}, "max_players": {""}, "autosave_interval": {""}, "autosave_slots": {""}})
		if rep.StatusCode != http.StatusOK {
			t.Fatalf("preview %d:\n%s", rep.StatusCode, rep.body)
		}
		g.wantRedirectToPrefix(g.post(path+"/confirm", url.Values{"token": {tokenOf(t, rep.body)}}), path+"?saved=1")
		data := snapsEventWhere(t, r, func(d string) bool { return strings.Contains(d, "Before settings change") })
		if strings.Contains(data, "No snapshots yet") {
			t.Errorf("the card still says there are none:\n%s", data)
		}
	})
}

func (g *gameRig) wantRedirectToPrefix(rep reply, prefix string) {
	g.t.Helper()
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(rep.Header.Get("Location"), prefix) {
		g.t.Fatalf("got %d to %q, want 303 to %s...\n%s", rep.StatusCode, rep.Header.Get("Location"), prefix, rep.body)
	}
}

// eventsAfterRegions opens a world's live stream and reads until every
// region has arrived once, so what follows is a change.
func (g *gameRig) eventsAfterRegions(t *testing.T, id string) (*http.Response, *bufio.Reader) {
	t.Helper()
	resp := g.openEvents(id, true)
	r := bufio.NewReader(resp.Body)
	for seen := map[string]bool{}; len(seen) < len(liveRegions); {
		name, _, err := readEvent(t, r)
		if err != nil {
			_ = resp.Body.Close()
			t.Fatal(err)
		}
		seen[name] = true
	}
	return resp, r
}

// snapsEventWhere returns the first snaps event whose HTML satisfies ok,
// failing the test when none comes within ten seconds.
func snapsEventWhere(t *testing.T, r *bufio.Reader, ok func(data string) bool) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				return
			}
			if name == "snaps" && ok(data) {
				got <- data
				return
			}
		}
	}()
	select {
	case data := <-got:
		return data
	case <-time.After(10 * time.Second):
		t.Fatal("the snapshot card never followed the change")
		return ""
	}
}
