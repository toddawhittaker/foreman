package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 8.1, 16.3: the Server page names who it lists online on its stream's
// address, so the stream's first send reads out each join and leave since
// the page was drawn. The list is client input: one past its bounds, or with
// a control character, counts as not named, as an old page's does.
func TestShownOnline(t *testing.T) {
	long := strings.Repeat("a", maxShownOnlineBytes)
	many := strings.TrimSuffix(strings.Repeat("p\n", maxShownOnline+1), "\n")
	for _, c := range []struct {
		name   string
		query  url.Values
		lastID string
		want   []string
		known  bool
	}{
		{"not named", url.Values{}, "", nil, false},
		{"nobody", url.Values{shownOnlineParam: {""}}, "", nil, true},
		{"two", url.Values{shownOnlineParam: {"alice\ncarol"}}, "", []string{"alice", "carol"}, true},
		{"too long", url.Values{shownOnlineParam: {long + "a"}}, "", nil, false},
		{"too many", url.Values{shownOnlineParam: {many}}, "", nil, false},
		{"empty name", url.Values{shownOnlineParam: {"alice\n\ncarol"}}, "", nil, false},
		{"control character", url.Values{shownOnlineParam: {"al\x00ice"}}, "", nil, false},
		{"carriage return", url.Values{shownOnlineParam: {"alice\r\ncarol"}}, "", nil, false},
		{"twice", url.Values{shownOnlineParam: {"alice", "carol"}}, "", nil, false},
		// After a reconnect the page shows what its stream last sent, not
		// the list it was drawn with, so the list is not known.
		{"reconnect", url.Values{shownOnlineParam: {"alice"}}, "running", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, gamePath("base", "events")+"?"+c.query.Encode(), nil)
			if c.lastID != "" {
				req.Header.Set("Last-Event-ID", c.lastID)
			}
			got, known := shownOnline(req)
			if known != c.known || !slices.Equal(got, c.want) {
				t.Errorf("shownOnline = %q, %v; want %q, %v", got, known, c.want, c.known)
			}
		})
	}
}

// The page names the players its panel lists online, and the stream reads
// back the same list; a list too long to name is left out.
func TestServerPageNamesWhoIsOnline(t *testing.T) {
	players := func(names ...string) ServerPage {
		return serverCase(game.StateRunning, func(p *ServerPage) {
			p.PlayersKnown = true
			for _, n := range names {
				p.Players = append(p.Players, game.Player{Name: n, Duration: time.Minute})
			}
		})
	}
	read := func(p ServerPage) ([]string, bool) {
		return shownOnline(httptest.NewRequest(http.MethodGet, p.liveURL(), nil))
	}
	if got, known := read(players("alice", "carol")); !known || !slices.Equal(got, []string{"alice", "carol"}) {
		t.Errorf("two online: read back %q, %v", got, known)
	}
	if got, known := read(serverCase(game.StateStopped, func(*ServerPage) {})); !known || len(got) != 0 {
		t.Errorf("stopped: read back %q, %v; want nobody, known", got, known)
	}
	var lots []string
	for i := range maxShownOnline + 1 {
		lots = append(lots, "p"+strings.Repeat("x", i%40))
	}
	p := players(lots...)
	if u := p.liveURL(); strings.Contains(u, shownOnlineParam+"=") {
		t.Errorf("a list past its bounds is named: %d bytes", len(u))
	}
}
