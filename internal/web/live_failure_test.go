package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
)

// DESIGN 7.5: a failure the page does not show yet, such as one that
// happened while the stream was away, is read out with its reason on the
// first send. The page names the failure it shows in the stream's address,
// and a reconnect in Last-Event-ID, which each event sets to the state and
// the failure sent; a failure the page already shows is not said again.
func TestLiveFirstSendSaysAFailureThePageDoesNotShow(t *testing.T) {
	r := newTestRenderer(t)
	at := scheduleNow
	failed := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: &game.StartError{Kind: game.StartLoadFailed}, At: at}, true
	})
	key := failed.failureKey()
	if key == "" {
		t.Fatal("a failed result has no key")
	}
	first := func(req *http.Request) (said, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		l := &liveStream{w: rec, rc: http.NewResponseController(rec), render: r, sent: map[string]string{}, shown: shownState(req)}
		l.shownFail, l.failKnown = shownFailure(req)
		if err := l.send(failed); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range reAnnounce.FindAllStringSubmatch(rec.Body.String(), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " | "), rec.Body.String()
	}
	events := func(query, lastID string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, gamePath("base", "events")+query, nil)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		return req
	}
	want := "Error: The game did not start: it could not load the save."

	// Clicked Start, the stream dropped, the start failed, the browser came
	// back naming the last state it had.
	said, body := first(events("?shown=starting&failed=", "starting"))
	if said != want {
		t.Errorf("a failure during the reconnect gap: said %q, want %q", said, want)
	}
	if events, ids := strings.Count(body, "event: "), strings.Count(body, "\nid: stopped "+key+"\n"); events == 0 || ids != events {
		t.Errorf("%d events, %d of them name the state and failure sent:\n%s", events, ids, body)
	}
	// The page drawn before the stream opened, with no failure on it.
	if said, _ := first(events("?shown=stopped&failed=", "")); said != want {
		t.Errorf("a failure between the page's drawing and the stream's opening: said %q", said)
	}
	// The failure the page already shows is not said again, whether the
	// page was drawn with it or its stream sent it before a reconnect.
	if said, _ := first(events("?shown=stopped&failed="+key, "")); said != "" {
		t.Errorf("the failure the page was drawn with was said again: %q", said)
	}
	if said, _ := first(events("?shown=starting&failed=", "stopped "+key)); said != "" {
		t.Errorf("the failure the stream sent before the reconnect was said again: %q", said)
	}
	// A stream that does not know what the page shows stays silent, as the
	// Console and Chat pages' do.
	if said, _ := first(events("?shown=stopped", "")); said != "" {
		t.Errorf("a stream that does not know the page's failure said %q", said)
	}

	for _, c := range []struct {
		query, lastID string
		state         game.State
		fail          string
		known         bool
	}{
		{"?shown=running&failed=", "", game.StateRunning, "", true},
		{"?shown=running&failed=" + key, "", game.StateRunning, key, true},
		{"?shown=running", "", game.StateRunning, "", false},
		{"?shown=running", "stopped " + key, game.StateStopped, "", false},
		{"?shown=running&failed=", "stopped " + key, game.StateStopped, key, true},
		{"?shown=running&failed=" + key, "stopped", game.StateStopped, "", true},
		// A Last-Event-ID that is not the stream's own leaves the address's.
		{"?shown=running&failed=" + key, "42", game.StateRunning, key, true},
		{"?shown=running&failed=" + key, "nonsense " + key, game.StateRunning, key, true},
	} {
		req := events(c.query, c.lastID)
		if got := shownState(req); got != c.state {
			t.Errorf("address %q, Last-Event-ID %q: shown %q, want %q", c.query, c.lastID, got, c.state)
		}
		if fail, known := shownFailure(req); fail != c.fail || known != c.known {
			t.Errorf("address %q, Last-Event-ID %q: failure %q %v, want %q %v", c.query, c.lastID, fail, known, c.fail, c.known)
		}
	}

	// The Server page names the failure it was drawn with, or none.
	if u := failed.liveURL(); !strings.Contains(u, shownFailureParam+"="+url.QueryEscape(key)) {
		t.Errorf("live URL %q does not name the failure the page shows", u)
	}
	if u := serverCase(game.StateStopped, func(*ServerPage) {}).liveURL(); !strings.Contains(u, shownFailureParam+"=") {
		t.Errorf("live URL %q does not say the page shows no failure", u)
	}
}
