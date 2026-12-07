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
		// The bound is on the encoded value: each of these names is a third
		// as long in bytes as on the address.
		{"too long encoded", url.Values{shownOnlineParam: {strings.Repeat("工", maxShownOnlineBytes/9+1)}}, "", nil, false},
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
	// A page that could not read the players lists nobody without knowing
	// it, so it names no list; a stopped or starting game has nobody on.
	for _, s := range []game.State{game.StateRunning, game.StateUnknown, game.StateCrashed, game.StateStopping} {
		p := serverCase(s, func(p *ServerPage) { p.PlayersError = s == game.StateRunning })
		if u := p.liveURL(); strings.Contains(u, shownOnlineParam+"=") {
			t.Errorf("%s, players not read: the page names a list: %s", s, u)
		}
	}
	if got, known := read(serverCase(game.StateStarting, func(*ServerPage) {})); !known || len(got) != 0 {
		t.Errorf("starting: read back %q, %v; want nobody, known", got, known)
	}
	// Names that fit decoded but not encoded are left out.
	var wide []string
	for range 4 {
		wide = append(wide, strings.Repeat("工", 60))
	}
	if v, _ := shownOnlineValue(wide); len(v) > maxShownOnlineBytes || len(url.QueryEscape(v)) <= maxShownOnlineBytes {
		t.Fatalf("the names must fit decoded and not encoded: %d bytes, %d encoded", len(v), len(url.QueryEscape(v)))
	}
	if u := players(wide...).liveURL(); strings.Contains(u, shownOnlineParam+"=") {
		t.Errorf("a list past its encoded bound is named: %d bytes", len(u))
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

// SPEC 16.3: the players panel carries who it lists online as the stream's
// address names them, so live.js keeps the address in step with the panel
// and a stream htmx opens again with no Last-Event-ID, as after Back from
// the mods plan, compares with what the page shows, not with the page as it
// was drawn. A panel that does not know who is on carries nothing.
func TestPlayersPanelCarriesWhoItListsOnline(t *testing.T) {
	listed := func(p ServerPage) (string, bool) {
		t.Helper()
		html, err := renderComponent(t, "server-players", p)
		if err != nil {
			t.Fatal(err)
		}
		_, after, ok := strings.Cut(html, `data-listed-online="`)
		if !ok {
			return "", false
		}
		v, _, _ := strings.Cut(after, `"`)
		return v, true
	}
	p := serverCase(game.StateRunning, func(p *ServerPage) {
		p.PlayersKnown = true
		p.Players = []game.Player{{Name: "alice", Duration: time.Minute}, {Name: "carol", Duration: time.Minute}}
	})
	got, ok := listed(p)
	want := url.Values{}
	want.Set(shownOnlineParam, got)
	if !ok || !strings.Contains(p.liveURL(), want.Encode()) {
		t.Errorf("two online: the panel carries %q, %v; the address is %s", got, ok, p.liveURL())
	}
	if got, ok := listed(serverCase(game.StateStopped, func(*ServerPage) {})); !ok || got != "" {
		t.Errorf("stopped: the panel carries %q, %v; want nobody, known", got, ok)
	}
	if got, ok := listed(serverCase(game.StateRunning, func(p *ServerPage) { p.PlayersError = true })); ok {
		t.Errorf("players not read: the panel carries %q", got)
	}
}
