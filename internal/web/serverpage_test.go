package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// controlHTML renders the server page's control region.
func controlHTML(t *testing.T, p ServerPage) string {
	t.Helper()
	var b strings.Builder
	if err := newTestRenderer(t).Fragment(&b, i18n.English, p, "server-control"); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func pageHTML(t *testing.T, p Page) string {
	t.Helper()
	_, body := render(t, newTestRenderer(t), pageCase{status: http.StatusOK, user: "todd", page: p})
	return body
}

// DESIGN 5, A1: every action in the control region has an id that stays
// the same across live updates, so the browser can keep focus on it; the
// heading can take focus when the focused action goes away.
func TestControlActionsHaveStableIDs(t *testing.T) {
	failed := serverCase(game.StateStopped, func(p *ServerPage) {
		err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Text: "mod", StartAnyway: true}}}}
		p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err}, true
	})
	missing := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: game.ErrImageMissing}, true
	})
	restored := serverCase(game.StateRunning, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditRestore}, true
	})
	crashed := serverCase(game.StateCrashed, func(p *ServerPage) { p.Status.CrashReason = ". Factorio said: oops" })
	cases := []struct {
		page ServerPage
		ids  []string
	}{
		{serverCase(game.StateStopped, func(*ServerPage) {}), []string{"act-start"}},
		{serverCase(game.StateRunning, func(*ServerPage) {}), []string{"act-stop", "act-restart", "act-force-stop"}},
		{failed, []string{"act-start", "act-anyway"}},
		{missing, []string{"act-start", "act-pull"}},
		{restored, []string{"act-snapshot"}},
		{crashed, []string{"act-console", "act-stop", "act-force-stop"}},
	}
	for _, c := range cases {
		html := controlHTML(t, c.page)
		for _, id := range c.ids {
			if !strings.Contains(html, `id="`+id+`"`) {
				t.Errorf("%s: no id %q in\n%s", c.page.Status.State, id, html)
			}
		}
		// Every link and button has an id.
		for _, tag := range regexp.MustCompile(`<(a|button)\b[^>]*>`).FindAllString(html, -1) {
			if !strings.Contains(tag, ` id="`) {
				t.Errorf("%s: action without an id: %s", c.page.Status.State, tag)
			}
		}
	}
	body := pageHTML(t, serverCase(game.StateRunning, func(*ServerPage) {}))
	// After an operation, focus goes to the heading, which names the world and its state (DESIGN 5).
	if !strings.Contains(body, `<h1><span id="control-heading" tabindex="-1"><span id="server-title">`) || !strings.Contains(body, ` <span class="state state--running visually-hidden">Running</span></span></span></h1>`) {
		t.Errorf("the heading does not name the world and state, or cannot take focus:\n%s", body)
	}
	if !strings.Contains(body, "live.js") {
		t.Error("the server page does not load its script")
	}
}

// SPEC 8.1, A3: while the game starts or stops, the player panel says
// players are not listed, not that nobody can be online.
func TestPlayersPanelWhileStartingOrStopping(t *testing.T) {
	for state, want := range map[game.State]string{
		game.StateStarting:     "Players are not listed while the server is starting.",
		game.StateStopping:     "Players are not listed while the server is stopping.",
		game.StateStopped:      "Nobody can be online while the game is not running.",
		game.StateCrashed:      "Nobody can be online while the game is not running.",
		game.StateCrashLooping: "Nobody can be online while the game is not running.",
	} {
		var b strings.Builder
		if err := newTestRenderer(t).Fragment(&b, i18n.English, serverCase(state, func(*ServerPage) {}), "server-players"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), want) {
			t.Errorf("%s: %s, want %q", state, b.String(), want)
		}
	}
}

// DESIGN 7.3: a crash is a warning, not an error.
func TestCrashNoticesAreWarnings(t *testing.T) {
	for _, s := range []game.State{game.StateCrashed, game.StateCrashLooping} {
		html := controlHTML(t, serverCase(s, func(*ServerPage) {}))
		if !strings.Contains(html, `<div class="message message--warning">`) || !strings.Contains(html, "<strong>Warning:</strong>") {
			t.Errorf("%s: %s", s, html)
		}
		if strings.Contains(html, "message--error") {
			t.Errorf("%s shown as an error", s)
		}
	}
}

// A9: lists with their markers removed keep the list role for VoiceOver.
func TestUnmarkedListsKeepTheirRole(t *testing.T) {
	starting := serverCase(game.StateStarting, func(p *ServerPage) {
		p.Status.Operation = &game.Operation{Action: game.AuditStart, Steps: []game.Step{{Name: game.StepLoad, State: game.StepProgress}}}
	})
	worlds := WorldsPage{Worlds: []world.Summary{{ID: "base", Name: "Base"}}}
	console := ConsolePage{World: world.Summary{ID: "base", Name: "Base"}, HasWorld: true,
		History: []consoleEntry{{Command: "/time", Last: true}}}
	for name, want := range map[string]struct {
		page Page
		list string
	}{
		"steps":   {starting, `<ol class="steps" role="list">`},
		"tabs":    {starting, `<ul class="tabs" role="list">`},
		"worlds":  {worlds, `<ul class="worlds" role="list">`},
		"console": {console, `<ol class="console-history" role="list">`},
	} {
		if body := pageHTML(t, want.page); !strings.Contains(body, want.list) {
			t.Errorf("%s: no %s", name, want.list)
		}
	}
}

// A paused container and a game that is not ready are refusals the admin
// can act on, worded plainly.
func TestPausedAndNotReadyAreWorded(t *testing.T) {
	for _, err := range []error{game.ErrPaused, game.ErrNotReady} {
		if status, msg := gameErrorText(err); status != http.StatusConflict || msg != sentence(err) {
			t.Errorf("%v: %d %q", err, status, msg)
		}
		if got := english(failureText(err)); got != sentence(err) {
			t.Errorf("%v shown as %q", err, got)
		}
	}
}

// SPEC 7.3, 7.9: a start of a world that is not active is a refusal with
// its own words, not a 500.
func TestNotActiveIsWorded(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{game.NotActiveError{Name: "Bravo"}, "Bravo is not the active world. Switch to it first."},
		{fmt.Errorf("start: %w", game.NotActiveError{Name: "Bravo"}), "Bravo is not the active world."},
	} {
		status, msg := gameErrorText(c.err)
		if status != http.StatusConflict || !strings.Contains(msg, c.want) {
			t.Errorf("%v: %d %q, want 409 containing %q", c.err, status, msg, c.want)
		}
		if got := english(failureText(c.err)); got != msg {
			t.Errorf("%v shown as %q", c.err, got)
		}
	}
}

// SPEC 7.7: a forced stop that interrupted a switch shows the operation's
// error, which names the world it stopped, not the bare cancellation.
func TestForcedStopInterruptingASwitchNamesTheWorld(t *testing.T) {
	opErr := &game.ForcedStopError{World: "Alpha", Stopped: true}
	st := game.Status{Operation: &game.Operation{Action: game.AuditSwitch, Done: true, Error: opErr.Error(), Err: opErr}}
	p := ServerPage{World: worldSummary("alpha"), HasWorld: true, Status: st, HaveResult: true,
		Result: actionResult{Action: game.AuditSwitch, Err: game.ErrCancelled}}
	f := p.Failure()
	if f == nil || english(f.Message) != "A forced stop interrupted this. It stopped the game of Alpha." || f.In != "operation" {
		t.Fatalf("failure: %+v", f)
	}
	if got := english(resultAnnouncement(p)); got != "Error: "+english(f.Message) {
		t.Errorf("announcement: %q", got)
	}

	// Without an operation error to name, the plain cancellation shows.
	p.Status = game.Status{}
	if f := p.Failure(); f == nil || english(f.Message) != sentence(game.ErrCancelled) {
		t.Errorf("plain: %+v", f)
	}
}

// A refused game network says what to change, not "see the log".
func TestNetworkRefusalIsShown(t *testing.T) {
	err := fmt.Errorf("start: %w", &game.NetworkError{Kind: game.NetworkUnset})
	want := "Foreman could not"
	if status, msg := gameErrorText(err); status != http.StatusConflict || msg != sentence(errors.Unwrap(err)) {
		t.Errorf("gameError: %d %q", status, msg)
	}
	if got := english(failureText(err)); got != sentence(errors.Unwrap(err)) || strings.HasPrefix(got, want) {
		t.Errorf("shown as %q", got)
	}
}

var reAnnounce = regexp.MustCompile(`<div hx-swap-oob="innerHTML:#announcer">([^<]*)</div>`)

var reToast = regexp.MustCompile(`<div class="toast toast--(\w+)" data-toast(?: data-toast-key="[^"]*")?(?: data-drop="[^"]*")?(?: data-said)?>\s*(?:data: )?<p class="toast__text"><strong>[^<]*</strong> <span data-toast-text>(.*?)</span></p>`)

// DESIGN 7.5, A2: a live page reads out a state change, and a failed
// operation in its place; a finished one's result is a toast, which reads
// itself out (DESIGN 6) unless the update has a sentence, which then reads
// the toast first. The first send is silent.
func TestLiveAnnouncements(t *testing.T) {
	r := newTestRenderer(t)
	var toasted string
	send := func(l *liveStream, p ServerPage) string {
		t.Helper()
		rec := httptest.NewRecorder()
		l.w, l.rc = rec, http.NewResponseController(rec)
		if err := l.send(p); err != nil {
			t.Fatal(err)
		}
		var said, toasts []string
		for _, m := range reAnnounce.FindAllStringSubmatch(rec.Body.String(), -1) {
			said = append(said, m[1])
		}
		for _, m := range reToast.FindAllStringSubmatch(rec.Body.String(), -1) {
			// The Done toast's time is a <time> element; its words are what count.
			toasts = append(toasts, m[1]+": "+reTag.ReplaceAllString(m[2], ""))
		}
		toasted = strings.Join(toasts, " | ")
		return strings.Join(said, " | ")
	}
	failed := func(s game.State, err error) ServerPage {
		return serverCase(s, func(p *ServerPage) { p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err}, true })
	}
	startFailed := &game.StartError{Kind: game.StartLoadFailed}

	l := &liveStream{render: r, sent: map[string]string{}}
	if got := send(l, failed(game.StateStopped, startFailed)); got != "" {
		t.Errorf("first send said %q", got)
	}

	l = &liveStream{render: r, sent: map[string]string{}}
	send(l, serverCase(game.StateStopped, func(*ServerPage) {}))
	if got := send(l, serverCase(game.StateStarting, func(*ServerPage) {})); got != "Server is now starting" {
		t.Errorf("starting: %q", got)
	}
	want := "Error: The game did not start: it could not load the save."
	if got := send(l, failed(game.StateStopped, startFailed)); got != want {
		t.Errorf("failed start: %q, want %q", got, want)
	}
	if got := send(l, failed(game.StateStopped, startFailed)); got != "" {
		t.Errorf("the same failure again: %q", got)
	}
	if got := send(l, failed(game.StateRunning, startFailed)); got != "Server is now running" {
		t.Errorf("a state change after a failure: %q", got)
	}
	if got := send(l, failed(game.StateCrashed, startFailed)); got != "Server is now crashed" {
		t.Errorf("a crash after a failure: %q", got)
	}

	// A new result and a state change together: the result is said, and the
	// state is on the page.
	l = &liveStream{render: r, sent: map[string]string{}}
	send(l, serverCase(game.StateRunning, func(*ServerPage) {}))
	if got := send(l, failed(game.StateStopped, startFailed)); got != want {
		t.Errorf("a new failure with a state change: %q, want %q", got, want)
	}

	l = &liveStream{render: r, sent: map[string]string{}}
	send(l, serverCase(game.StateStopping, func(*ServerPage) {}))
	restored := serverCase(game.StateRunning, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditRestore, At: msgT0}, true
	})
	// The toast's words go first in the update's sentence, so the state
	// read with them does not replace them (DESIGN 7.5).
	if got := send(l, restored); !strings.HasPrefix(got, "Done: The world is restored") || !strings.HasSuffix(got, " Server is now running") ||
		!strings.HasPrefix(toasted, "success: The world is restored") {
		t.Errorf("restore: said %q, toasts %q", got, toasted)
	}
	if got := send(l, restored); got != "" || toasted != "" {
		t.Errorf("the same restore again: said %q, toasts %q", got, toasted)
	}
	// The same words for a later action are a new toast.
	again := restored
	again.Result.At = msgT0.Add(time.Minute)
	if send(l, again); !strings.HasPrefix(toasted, "success: The world is restored") {
		t.Errorf("a later restore: toasts %q", toasted)
	}

	l = &liveStream{render: r, sent: map[string]string{}}
	send(l, serverCase(game.StateRunning, func(*ServerPage) {}))
	other := serverCase(game.StateRunning, func(p *ServerPage) {
		p.Others = []actionResult{{Action: game.AuditStop, Err: game.ErrNotRunning}}
	})
	if got := send(l, other); got != "" || toasted != "error: The stop asked for during another action did not finish: The game is not running." {
		t.Errorf("a refused stop: said %q, toasts %q", got, toasted)
	}
	// A failure stays on the plate and is said; it is no toast.
	l = &liveStream{render: r, sent: map[string]string{}}
	send(l, serverCase(game.StateStopped, func(*ServerPage) {}))
	if send(l, failed(game.StateStopped, startFailed)); toasted != "" {
		t.Errorf("a failure was a toast: %q", toasted)
	}
}

// DESIGN 7.5: a state that changed after the page was drawn and before its
// stream opened, or while the stream was away, is read out with the first
// send; the state the page already shows is not. The page names its state
// in the stream's address, and a reconnect in Last-Event-ID, which each
// event sets to the state sent.
func TestLiveFirstSendSaysAStateThePageDoesNotShow(t *testing.T) {
	r := newTestRenderer(t)
	first := func(shown, now game.State) (said, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		l := &liveStream{w: rec, rc: http.NewResponseController(rec), render: r, sent: map[string]string{}, shown: shown}
		if err := l.send(serverCase(now, func(*ServerPage) {})); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range reAnnounce.FindAllStringSubmatch(rec.Body.String(), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " | "), rec.Body.String()
	}
	said, body := first(game.StateRunning, game.StateCrashed)
	if said != "Server is now crashed" {
		t.Errorf("drawn running, crashed when the stream opened: said %q", said)
	}
	if events, ids := strings.Count(body, "event: "), strings.Count(body, "\nid: crashed\n"); events == 0 || ids != events {
		t.Errorf("%d events, %d of them name the state sent:\n%s", events, ids, body)
	}
	if said, _ := first(game.StateRunning, game.StateRunning); said != "" {
		t.Errorf("the state the page shows was said again: %q", said)
	}
	if said, _ := first("", game.StateCrashed); said != "" {
		t.Errorf("a stream that does not know what the page shows said %q", said)
	}

	for _, c := range []struct {
		query, lastID string
		want          game.State
	}{
		{"?shown=running", "", game.StateRunning},
		{"?shown=running", "crashed", game.StateCrashed},
		{"?op=3&shown=stopped", "", game.StateStopped},
		{"", "", ""},
		{"?shown=nonsense", "", ""},
		// A Last-Event-ID that is not a state is not this stream's own, such
		// as one a proxy or another stream set: the address's state stands.
		{"?shown=running", "42", game.StateRunning},
		{"?shown=running", "nonsense", game.StateRunning},
		{"", "42", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, gamePath("base", "events")+c.query, nil)
		if c.lastID != "" {
			req.Header.Set("Last-Event-ID", c.lastID)
		}
		if got := shownState(req); got != c.want {
			t.Errorf("address %q, Last-Event-ID %q: shown %q, want %q", c.query, c.lastID, got, c.want)
		}
	}

	// With such a Last-Event-ID, a crash before the stream opened is still
	// read out.
	req := httptest.NewRequest(http.MethodGet, gamePath("base", "events")+"?shown=running", nil)
	req.Header.Set("Last-Event-ID", "42")
	if said, _ := first(shownState(req), game.StateCrashed); said != "Server is now crashed" {
		t.Errorf("drawn running, a Last-Event-ID of 42, crashed when the stream opened: said %q", said)
	}

	// Each page that opens the stream names the state it was drawn with.
	status := game.Status{World: "base", State: game.StateRunning}
	sum := world.Summary{ID: "base", Name: "Base"}
	for name, p := range map[string]interface{ liveURL() string }{
		"server":  serverCase(game.StateRunning, func(*ServerPage) {}),
		"console": ConsolePage{World: sum, HasWorld: true, Status: status},
		"chat":    ChatPage{World: sum, HasWorld: true, Status: status},
	} {
		if got := p.liveURL(); !strings.Contains(got, shownStateParam+"=running") {
			t.Errorf("%s page: live URL %q does not name its state", name, got)
		}
	}
}

// The error of an action asked for while another ran is shown on its
// own, and never in place of the first action's result.
func TestOtherActionsErrorShownApart(t *testing.T) {
	p := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditRestart, Err: game.ErrSaveTimeout}, true
		p.Others = []actionResult{{Action: game.AuditStop, Err: game.ErrNotRunning}}
	})
	html := controlHTML(t, p)
	if !strings.Contains(html, "did not finish saving in time") {
		t.Errorf("missing the failure in\n%s", html)
	}
	// The other action's error is a toast of its own (DESIGN 6).
	if ts := p.ResultToasts(); len(ts) != 1 || !ts[0].Error || english(ts[0].Text) != "The stop asked for during another action did not finish: The game is not running." {
		t.Errorf("toasts %+v", ts)
	}
}

// SPEC 7.4, 8.9, 17.4: a refusal with a choice is a Warning whose box is the
// confirmation, with no advice to fix the world first; a plain refusal is an
// Error with the blocked-start note. The check step reads "Refused" in words.
func TestRefusalBoxAndStepWord(t *testing.T) {
	refused := func(anyway bool, action string, state game.State) ServerPage {
		return serverCase(state, func(p *ServerPage) {
			p.StopSeconds = 60
			err := game.Refusal(&game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemModMissing,
				Text: "a.zip uses m, but this world has no file for it.", Mods: []string{"m"}, StartAnyway: anyway}}}})
			p.Status.Operation = &game.Operation{Action: action, Done: true, Error: err.Error(), Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepFailed}, {Name: game.StepLoad, State: game.StepSkipped}}}
			p.Result, p.HaveResult = actionResult{Action: action, Err: err}, true
		})
	}
	cases := []struct {
		name       string
		page       ServerPage
		want, nots []string
	}{
		{"start anyway", refused(true, game.AuditStart, game.StateStopped),
			[]string{`step-state--warning">Refused<`, "<strong>Warning:</strong>", `&#34;Before start anyway&#34;`,
				`action="/worlds/base/start"`, `name="anyway" value="1"`, ">Start anyway</button>", "To undo, restore that snapshot"},
			[]string{"Fix the world first", "Try to start again", "button--primary", `name="countdown"`, "Failed"}},
		{"restart anyway", refused(true, game.AuditRestart, game.StateRunning),
			[]string{`action="/worlds/base/restart"`, `name="countdown" value="60"`, "60-second countdown", ">Restart anyway</button>"},
			[]string{"Fix the world first"}},
		{"restart anyway follows the countdown setting", func() ServerPage {
			p := refused(true, game.AuditRestart, game.StateRunning)
			p.StopSeconds = 20
			return p
		}(), []string{`name="countdown" value="20"`, "20-second countdown"}, []string{"60-second"}},
		{"restart anyway of a stopped game", refused(true, game.AuditRestart, game.StateStopped),
			[]string{">Restart anyway</button>", `&#34;Before start anyway&#34;`},
			[]string{"countdown, save the game and stop it"}},
		{"save newer than the world", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Status.Operation = &game.Operation{Action: game.AuditStart, Done: true, Error: errSaveNewer.Error(), Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepFailed}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: errSaveNewer}, true
		}), []string{`step-state--failed">Refused<`}, []string{"Failed"}},
		{"changed since shown", serverCase(game.StateStopped, func(p *ServerPage) {
			err := &game.PrecheckError{Changed: true, Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemSaveUnreadable, Text: "x", StartAnyway: true}}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err}, true
		}), []string{"changed since the page showed it", "Read the message again", `name="seen" value="save-unreadable:;running=false"`}, nil},
		{"plain refusal", refused(false, game.AuditStart, game.StateStopped),
			[]string{`step-state--failed">Refused<`, "<strong>Error:</strong>", "Fix the world first", "Try to start again"},
			[]string{"Start anyway", `name="anyway"`, "Failed"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			html := controlHTML(t, c.page)
			for _, w := range c.want {
				if !strings.Contains(html, w) {
					t.Errorf("lacks %q:\n%s", w, html)
				}
			}
			for _, n := range c.nots {
				if strings.Contains(html, n) {
					t.Errorf("has %q:\n%s", n, html)
				}
			}
		})
	}
}

// DESIGN 7.5: the read-out of a refusal with a choice says the choice is
// there, so a screen reader user knows to look for it.
func TestRefusalAnnouncementNamesTheChoice(t *testing.T) {
	for action, verb := range map[string]string{game.AuditStart: "start anyway", game.AuditRestart: "restart anyway", game.AuditSwitch: "switch anyway"} {
		p := serverCase(game.StateStopped, func(p *ServerPage) {
			err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemSaveUnreadable, Text: "x", StartAnyway: true}}}}
			p.Result, p.HaveResult = actionResult{Action: action, Err: err, Target: "other"}, true
		})
		if got, want := english(resultAnnouncement(p)), "You can "+verb+"; the choice is below."; !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", action, got, want)
		}
	}
}

// SPEC 7.4, 17.9, DESIGN 7.4: a mod change the pre-start check stops, after
// the change, states its one problem in the lead, offers the main fix first
// and the restore second, and keeps going ahead anyway, with its steps,
// behind its own choice. It never sends the admin to copy files on the host.
func TestRefusalOrdersFixRestoreAnyway(t *testing.T) {
	p := serverCase(game.StateRunning, func(p *ServerPage) {
		err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemModMissing,
			Save: "a.zip", Mods: []string{"m"}, StartAnyway: true}}}}
		p.Result, p.HaveResult = actionResult{Action: game.AuditMods, Err: err, Undo: "20261107T100000Z"}, true
	})
	html := controlHTML(t, p)
	order := []string{"does not match the world: a.zip uses m", `id="act-fix"`, `Restore &#34;Before mod change&#34;`,
		`<details class="disclosure anyway">`, `<summary id="act-anyway-open">Or start anyway</summary>`, "If you choose Start anyway", `id="act-anyway"`}
	at := -1
	for _, w := range order {
		i := strings.Index(html, w)
		if i <= at {
			t.Fatalf("%q is missing or out of order:\n%s", w, html)
		}
		at = i
	}
	for _, n := range []string{"<li>a.zip", "cannot add mods", "on the host"} {
		if strings.Contains(html, n) {
			t.Errorf("has %q:\n%s", n, html)
		}
	}
}

// A gauge warns over 75 percent and is in danger over 90; the levels are
// fixed here so a change to them is a deliberate one.
func TestLoadLevel(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want string
	}{
		{0, ""}, {50, ""}, {75, ""}, {75.1, "warn"}, {90, "warn"}, {90.1, "danger"}, {100, "danger"},
	} {
		if got := loadLevel(c.v); got != c.want {
			t.Errorf("loadLevel(%v) = %q, want %q", c.v, got, c.want)
		}
	}
}

// WCAG 1.4.1: a high load is said in words, not by the meter's colour
// alone, and memory's share of its limit is written out.
func TestHighLoadIsWorded(t *testing.T) {
	for _, c := range []struct {
		name     string
		cpu      float64
		memory   uint64
		want     []string
		wantNone []string
	}{
		{"calm", 20, 1 << 29, []string{"gauge--ok", "13% of the limit"}, []string{"gauge__level"}},
		{"high", 80, 7 << 29, []string{"gauge--warn", "<span class=\"gauge__level\">High</span>", "88% of the limit"}, []string{"Very high"}},
		{"very high", 95, 4 << 30, []string{"gauge--danger", "<span class=\"gauge__level\">Very high</span>", "100% of the limit"}, nil},
	} {
		p := serverCase(game.StateRunning, func(p *ServerPage) {
			p.Status.HaveUsage, p.Status.CPUPercent = true, c.cpu
			p.Status.MemoryBytes, p.Status.MemoryLimit = c.memory, 4<<30
		})
		facts := fragmentHTML(t, p, "server-facts")
		wantAll(t, c.name, facts, c.want...)
		wantNone(t, c.name, facts, c.wantNone...)
	}
}

// SPEC 7.4, 9.4, 17.9: the pre-start check after a mod change has stopped
// the game and applied the mods is the change failing: its step reads
// Failed, not Refused, and the fix it needs is still offered.
func TestModsCheckAfterTheChangeReadsFailed(t *testing.T) {
	p := serverCase(game.StateStopped, func(p *ServerPage) {
		err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemModMissing,
			Text: "a.zip uses m, but this world has no file for it.", Save: "a.zip", Mods: []string{"m"}, StartAnyway: true}}}}
		p.Status.Operation = &game.Operation{Action: game.AuditMods, Done: true, Error: err.Error(), Steps: []game.Step{
			{Name: game.StepStopContainer, State: game.StepDone}, {Name: game.StepSnapshotMods, State: game.StepDone}, {Name: game.StepApplyMods, State: game.StepDone},
			{Name: game.StepCheck, State: game.StepFailed}, {Name: game.StepLoad, State: game.StepSkipped}}}
		p.Result, p.HaveResult = actionResult{Action: game.AuditMods, Err: err, Undo: "20261107T100000Z"}, true
	})
	html := controlHTML(t, p)
	for _, w := range []string{`step-state--failed">Failed<`, `id="act-fix"`} {
		if !strings.Contains(html, w) {
			t.Errorf("lacks %q:\n%s", w, html)
		}
	}
	if strings.Contains(html, ">Refused<") {
		t.Errorf("a mod change that changed the world reads Refused:\n%s", html)
	}
}

// SPEC 8.2, 14.8: a player's name that held a secret is shown as the mask.
// The mask is no player's name, so its row offers no kick, ban, admin or
// whitelist action, which would only write it into the game's lists and
// the audit log. The other rows keep theirs.
func TestPlayerRowOfAMaskedNameOffersNoActions(t *testing.T) {
	p := ServerPage{
		World:        world.Summary{ID: "w1", Name: "Home"},
		Status:       game.Status{State: game.StateRunning},
		PlayersKnown: true,
		Players:      []game.Player{{Name: game.Mask}, {Name: "carol"}},
	}
	rows := p.PlayerRows()
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}
	for _, r := range rows {
		if want := r.Name != game.Mask; r.Actions != want {
			t.Errorf("row %q offers actions %v, want %v", r.Name, r.Actions, want)
		}
	}
}
