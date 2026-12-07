package web

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/releases"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// metricsGet sends one GET /metrics in process.
func metricsGet(hn *harness, header http.Header) *httptest.ResponseRecorder {
	hn.t.Helper()
	return metricsReq(hn, http.MethodGet, header)
}

func metricsReq(hn *harness, method string, header http.Header) *httptest.ResponseRecorder {
	hn.t.Helper()
	r := httptest.NewRequest(method, PathMetrics, nil)
	for k, v := range header {
		r.Header[k] = v
	}
	r.RemoteAddr = peerUntrusted
	return hn.serve(r)
}

// aliceUser returns alice, adding her when she is missing.
func aliceUser(t *testing.T, hn *harness) store.User {
	t.Helper()
	if u, ok, _ := hn.store.UserByUsername(context.Background(), "alice"); ok {
		return u
	}
	return addTestUser(t, hn)
}

func metricsSecret(t *testing.T, hn *harness) string {
	t.Helper()
	secret, _ := apiToken(t, hn, aliceUser(t, hn), "Prometheus scraper", auth.ScopeMetrics)
	return secret
}

// scrape reads /metrics with a fresh metrics token and fails on any status
// but 200.
func scrape(t *testing.T, hn *harness, secret string) string {
	t.Helper()
	rec := metricsGet(hn, bearer(secret))
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape: %d %q", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// sample is one line of the text format.
type sample struct {
	name   string
	labels map[string]string
	value  float64
}

var (
	sampleRE = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{(.*)\})? (\S+)$`)
	labelRE  = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"`)
)

func samples(t *testing.T, body string) []sample {
	t.Helper()
	var out []sample
	for line := range strings.SplitSeq(body, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := sampleRE.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("not a sample: %q", line)
		}
		v, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			t.Fatalf("value of %q: %v", line, err)
		}
		labels := map[string]string{}
		for _, l := range labelRE.FindAllStringSubmatch(m[2], -1) {
			val, err := strconv.Unquote(`"` + l[2] + `"`)
			if err != nil {
				t.Fatalf("label of %q: %v", line, err)
			}
			labels[l[1]] = val
		}
		out = append(out, sample{name: m[1], labels: labels, value: v})
	}
	return out
}

// find returns the samples of name whose labels include want.
func find(all []sample, name string, want map[string]string) []sample {
	var out []sample
	for _, s := range all {
		if s.name != name {
			continue
		}
		match := true
		for k, v := range want {
			if s.labels[k] != v {
				match = false
			}
		}
		if match {
			out = append(out, s)
		}
	}
	return out
}

// one returns the single sample of name with want, failing when there is
// not exactly one.
func one(t *testing.T, all []sample, name string, want map[string]string) float64 {
	t.Helper()
	got := find(all, name, want)
	if len(got) != 1 {
		t.Fatalf("%s%v: %d samples, want 1", name, want, len(got))
	}
	return got[0].value
}

func absent(t *testing.T, all []sample, name string, want map[string]string) {
	t.Helper()
	if got := find(all, name, want); len(got) != 0 {
		t.Errorf("%s%v is present: %v", name, want, got)
	}
}

// scrapeUpdates is an update check that only reads memory, and counts the
// calls that would reach the internet.
type scrapeUpdates struct {
	newer, game string
	soon        int
}

func (f *scrapeUpdates) Newer(context.Context) string { return f.newer }
func (f *scrapeUpdates) CheckSoon()                   { f.soon++ }
func (f *scrapeUpdates) NewestGame(context.Context) (string, bool) {
	return f.game, f.game != ""
}

// countingReleases counts every call, each of which would reach the
// internet.
type countingReleases struct{ calls int }

func (c *countingReleases) Versions(context.Context) ([]string, error) {
	c.calls++
	return nil, nil
}

func (c *countingReleases) Latest(context.Context) (releases.Latest, error) {
	c.calls++
	return releases.Latest{}, nil
}

func (c *countingReleases) ImageSize(context.Context, string) (int64, error) {
	c.calls++
	return 0, nil
}

// metricsWorld makes an active world with a save of saveBytes and returns
// its id.
func metricsWorld(t *testing.T, hn *harness, name string, saveBytes int) string {
	t.Helper()
	ctx := context.Background()
	id, err := hn.worlds.Create(ctx, name, "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(hn.worlds.Dirs().Worlds, id, world.SavesDir, "base.zip")
	if err := os.WriteFile(p, make([]byte, saveBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := hn.store.SetActiveWorld(ctx, id, hn.clock.Now()); err != nil {
		t.Fatal(err)
	}
	return id
}

func (hn *harness) srv() *server { return hn.h.(*Handler).srv }

// SPEC 24.1, 24.2: no token or a bad one is 401, another scope 403, a
// metrics token 200, any method but GET 405, a foreign Origin 403.
func TestMetricsTokenGate(t *testing.T) {
	hn := newHarness(t, map[string]string{"FOREMAN_PUBLIC_URL": "https://foreman.example.org/"})
	secret := metricsSecret(t, hn)
	admin, _ := apiToken(t, hn, aliceUser(t, hn), "Admin", auth.ScopeAdmin)
	read, _ := apiToken(t, hn, aliceUser(t, hn), "Read", auth.ScopeRead)
	bad := bearer(auth.TokenPrefix + strings.Repeat("B", 43))
	for _, tc := range []struct {
		name   string
		method string
		header http.Header
		want   int
	}{
		{"no token", http.MethodGet, nil, http.StatusUnauthorized},
		{"bad token", http.MethodGet, bad, http.StatusUnauthorized},
		{"admin token", http.MethodGet, bearer(admin), http.StatusForbidden},
		{"read token", http.MethodGet, bearer(read), http.StatusForbidden},
		{"metrics token", http.MethodGet, bearer(secret), http.StatusOK},
		{"POST", http.MethodPost, bearer(secret), http.StatusMethodNotAllowed},
		{"PUT", http.MethodPut, bearer(secret), http.StatusMethodNotAllowed},
		{"foreign origin", http.MethodGet, http.Header{"Authorization": {"Bearer " + secret}, "Origin": {"https://evil.example"}}, http.StatusForbidden},
		{"own origin", http.MethodGet, http.Header{"Authorization": {"Bearer " + secret}, "Origin": {"https://foreman.example.org"}}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := metricsReq(hn, tc.method, tc.header)
			if rec.Code != tc.want {
				t.Errorf("%d, want %d: %q", rec.Code, tc.want, rec.Body)
			}
			if tc.want == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodGet {
				t.Errorf("Allow %q", rec.Header().Get("Allow"))
			}
		})
	}
	body := scrape(t, hn, secret)
	if !strings.Contains(body, "# TYPE foreman_http_requests_total counter") || !strings.Contains(body, "go_goroutines") {
		t.Errorf("the scrape lacks the pushed or the library's metrics:\n%s", body)
	}
}

// SPEC 24.1: OpenMetrics when the scraper asks for it.
func TestMetricsOpenMetrics(t *testing.T) {
	hn := newHarness(t, nil)
	h := bearer(metricsSecret(t, hn))
	h.Set("Accept", "application/openmetrics-text; version=1.0.0")
	rec := metricsGet(hn, h)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/openmetrics-text") ||
		!strings.HasSuffix(rec.Body.String(), "# EOF\n") {
		t.Errorf("%d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// SPEC 24.2, ruling 2: /metrics has no switch; it answers with MCP and the
// REST API off, by setting and by environment, and never reads a session.
func TestMetricsIgnoresAccessSwitches(t *testing.T) {
	for _, env := range []map[string]string{nil, {"FOREMAN_MCP": "off", "FOREMAN_API": "off"}} {
		hn := newHarness(t, env)
		c := hn.signIn()
		secret := metricsSecret(t, hn)
		if rec := metricsGet(hn, bearer(secret)); rec.Code != http.StatusOK {
			t.Errorf("env %v: %d", env, rec.Code)
		}
		if rec := metricsGet(hn, http.Header{"Cookie": {c.String()}}); rec.Code != http.StatusUnauthorized {
			t.Errorf("env %v: a session cookie alone read /metrics: %d", env, rec.Code)
		}
	}
}

// SPEC 24.2, 23.9: a metrics token is 403 on /mcp and /api/, and /metrics,
// /mcp and /api/ count toward one token's 120 requests a minute.
func TestMetricsSharesTokenBudget(t *testing.T) {
	hn := newHarness(t, nil)
	apiOnFor(t, hn)
	secret := metricsSecret(t, hn)
	for i := range auth.TokenRequestsPerMinute {
		var code, want int
		switch i % 3 {
		case 0:
			code, want = metricsGet(hn, bearer(secret)).Code, http.StatusOK
		case 1:
			code, want = mcpReq(hn, peerUntrusted, bearer(secret)).Code, http.StatusForbidden
		default:
			code, want = apiReq(hn, http.MethodGet, PathAPITools, "", bearer(secret)).Code, http.StatusForbidden
		}
		if code != want {
			t.Fatalf("request %d: %d, want %d", i+1, code, want)
		}
	}
	if rec := metricsGet(hn, bearer(secret)); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("/metrics after the shared minute's budget: %d", rec.Code)
	}
	hn.clock.Advance(time.Minute + time.Second)
	if rec := metricsGet(hn, bearer(secret)); rec.Code != http.StatusOK {
		t.Errorf("after the minute: %d", rec.Code)
	}
}

// SPEC 24.2, 14.19: failed token checks on /metrics count toward the same
// address limit as /mcp's.
func TestMetricsSharesAddressLimit(t *testing.T) {
	hn := newHarness(t, nil)
	mcpOn(t, hn)
	bad := bearer(auth.TokenPrefix + strings.Repeat("B", 43))
	for i := range auth.LimitPerAddress {
		if rec := metricsGet(hn, bad); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i+1, rec.Code)
		}
	}
	if rec := mcpReq(hn, peerUntrusted, bad); rec.Code != http.StatusTooManyRequests {
		t.Errorf("/mcp after /metrics failures: %d", rec.Code)
	}
}

// runningStatus is a game in game, as the monitor would hold it.
func runningStatus(id string) game.Status {
	return game.Status{
		World: id, State: game.StateRunning, StateSince: time.Now().Add(-90 * time.Second),
		Ticks: 216000, TicksKnown: true, UPS: 59.5, UPSKnown: true,
		Online:    []string{"alice", "bob"},
		HaveUsage: true, CPUSeconds: 12.5, MemoryBytes: 1 << 30, MemoryLimit: 4 << 30,
	}
}

// SPEC 24.5, 24.6, 24.7: a running world reports every game gauge, by world
// id; worlds, snapshots, disk and updates are there too.
func TestMetricsScrapeRunningWorld(t *testing.T) {
	up := &scrapeUpdates{newer: "v9.9.9", game: "2.1.30"}
	hn := newHarnessDeps(t, nil, nil, func(d *Deps) { d.Updates = up })
	id := metricsWorld(t, hn, "Base", 1234)
	snap, err := hn.worlds.TakeSnapshot(id, "Manual", "alice")
	if err != nil {
		t.Fatal(err)
	}
	st := runningStatus(id)
	st.StateSince = hn.clock.Now().Add(-90 * time.Second)
	hn.srv().metrics.status = func(string) game.Status { return st }
	all := samples(t, scrape(t, hn, metricsSecret(t, hn)))
	w := map[string]string{"world": id}
	for _, state := range telemetry.GameStates {
		want := 0.0
		if state == "running" {
			want = 1
		}
		if got := one(t, all, "foreman_game_state", map[string]string{"world": id, "state": state}); got != want {
			t.Errorf("state %s: %v", state, got)
		}
	}
	if got := one(t, all, "foreman_game_state_seconds", w); got != 90 {
		t.Errorf("state seconds %v", got)
	}
	checks := map[string]float64{
		"foreman_players_online":          2,
		"foreman_game_ticks":              216000,
		"foreman_game_ups":                59.5,
		"foreman_game_paused":             0,
		"foreman_game_cpu_seconds_total":  12.5,
		"foreman_game_memory_bytes":       1 << 30,
		"foreman_game_memory_limit_bytes": 4 << 30,
		"foreman_save_size_bytes":         1234,
		"foreman_game_update_available":   1,
		"foreman_snapshots_bytes":         -1, // present, size not checked
	}
	for name, want := range checks {
		if got := one(t, all, name, w); want >= 0 && got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	for _, p := range []string{"alice", "bob"} {
		one(t, all, "foreman_player_online", map[string]string{"world": id, "player": p})
	}
	if got := one(t, all, "foreman_snapshot_last_timestamp_seconds", w); int64(got) != snap.TakenAt.Unix() {
		t.Errorf("snapshot time %v, want %d", got, snap.TakenAt.Unix())
	}
	if got := one(t, all, "foreman_worlds", map[string]string{"state": "ready"}); got != 1 {
		t.Errorf("ready worlds %v", got)
	}
	for _, s := range []string{"unfinished", "archived", "deleted"} {
		if got := one(t, all, "foreman_worlds", map[string]string{"state": s}); got != 0 {
			t.Errorf("%s worlds %v", s, got)
		}
	}
	one(t, all, "foreman_data_volume_free_bytes", nil)
	if got := one(t, all, "foreman_update_available", map[string]string{"component": "foreman"}); got != 1 {
		t.Errorf("update available %v", got)
	}
	if up.soon != 0 {
		t.Errorf("the scrape asked the update check to run %d times", up.soon)
	}
}

// SPEC 24.6, 24.12: a stopped world has its state, nobody online and no
// run readings; with no release list read, game updates are absent, and a
// world on the newest release reads 0.
func TestMetricsScrapeStoppedWorld(t *testing.T) {
	up := &scrapeUpdates{}
	hn := newHarnessDeps(t, nil, nil, func(d *Deps) { d.Updates = up })
	id := metricsWorld(t, hn, "Base", 10)
	hn.srv().metrics.status = func(string) game.Status {
		return game.Status{World: id, State: game.StateStopped, StateSince: hn.clock.Now().Add(-time.Hour)}
	}
	secret := metricsSecret(t, hn)
	all := samples(t, scrape(t, hn, secret))
	w := map[string]string{"world": id}
	if got := one(t, all, "foreman_game_state", map[string]string{"world": id, "state": "stopped"}); got != 1 {
		t.Errorf("stopped %v", got)
	}
	for _, name := range []string{"foreman_players_online", "foreman_player_online", "foreman_game_ticks", "foreman_game_ups",
		"foreman_game_cpu_seconds_total", "foreman_game_memory_bytes", "foreman_game_memory_limit_bytes",
		"foreman_game_update_available", "foreman_snapshot_last_timestamp_seconds"} {
		absent(t, all, name, w)
	}
	one(t, all, "foreman_save_size_bytes", w)
	if got := one(t, all, "foreman_snapshots_bytes", w); got != 0 {
		t.Errorf("snapshot bytes with no snapshots: %v", got)
	}
	if got := one(t, all, "foreman_update_available", map[string]string{"component": "foreman"}); got != 0 {
		t.Errorf("update available %v", got)
	}
	up.game = "2.1.24"
	all = samples(t, scrape(t, hn, secret))
	if got := one(t, all, "foreman_game_update_available", w); got != 0 {
		t.Errorf("a world on the newest release: %v", got)
	}
}

// SPEC 24.6: with no active world there is no per-world game series.
func TestMetricsScrapeNoActiveWorld(t *testing.T) {
	hn := newHarness(t, nil)
	all := samples(t, scrape(t, hn, metricsSecret(t, hn)))
	for _, name := range []string{"foreman_game_state", "foreman_players_online", "foreman_save_size_bytes"} {
		absent(t, all, name, nil)
	}
	one(t, all, "foreman_worlds", map[string]string{"state": "ready"})
}

// SPEC 24.7: UPS is absent while paused, and paused reads 1.
func TestMetricsUPSAbsentWhilePaused(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	st := runningStatus(id)
	st.Paused, st.Online = true, nil
	hn.srv().metrics.status = func(string) game.Status { return st }
	secret := metricsSecret(t, hn)
	all := samples(t, scrape(t, hn, secret))
	w := map[string]string{"world": id}
	absent(t, all, "foreman_game_ups", w)
	if got := one(t, all, "foreman_game_paused", w); got != 1 {
		t.Errorf("paused %v", got)
	}
	st.Paused, st.UPSKnown = false, false
	all = samples(t, scrape(t, hn, secret))
	absent(t, all, "foreman_game_ups", w)
}

// SPEC 24.8, 24.9: names are cleaned, names that clean alike share a series,
// empty ones are left out, at most 200 series, and the count is everyone.
func TestMetricsPlayerLabels(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	st := runningStatus(id)
	st.Online = []string{"bob\x1b[31m", "bob\x07[31m", "", "ok"}
	for i := range 210 {
		st.Online = append(st.Online, fmt.Sprintf("p%03d", i))
	}
	hn.srv().metrics.status = func(string) game.Status { return st }
	all := samples(t, scrape(t, hn, metricsSecret(t, hn)))
	players := find(all, "foreman_player_online", map[string]string{"world": id})
	if len(players) != maxPlayerSeries {
		t.Errorf("%d player series, want %d", len(players), maxPlayerSeries)
	}
	if got := one(t, all, "foreman_players_online", map[string]string{"world": id}); got != float64(len(st.Online)) {
		t.Errorf("players online %v, want %d", got, len(st.Online))
	}
	one(t, all, "foreman_player_online", map[string]string{"world": id, "player": "bob�[31m"})
	absent(t, all, "foreman_player_online", map[string]string{"world": id, "player": ""})
	for _, p := range players {
		if strings.ContainsAny(p.labels["player"], "\x1b\x07") {
			t.Errorf("uncleaned name %q", p.labels["player"])
		}
	}
	// The first 200 distinct names are kept, in the game's order.
	one(t, all, "foreman_player_online", map[string]string{"world": id, "player": "p197"})
	absent(t, all, "foreman_player_online", map[string]string{"world": id, "player": "p198"})
}

// SPEC 24.6, 24.8: an unknown list (nil) gives no player count and no
// names; an empty one is nobody online.
func TestMetricsPlayersUnknownOrNobody(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	st := runningStatus(id)
	hn.srv().metrics.status = func(string) game.Status { return st }
	secret := metricsSecret(t, hn)
	w := map[string]string{"world": id}
	st.Online = nil
	all := samples(t, scrape(t, hn, secret))
	absent(t, all, "foreman_players_online", w)
	absent(t, all, "foreman_player_online", w)
	st.Online = []string{}
	all = samples(t, scrape(t, hn, secret))
	if got := one(t, all, "foreman_players_online", w); got != 0 {
		t.Errorf("nobody online: %v", got)
	}
	absent(t, all, "foreman_player_online", w)
}

// SPEC 24.3: snapshot figures are kept for 5 minutes, then read again.
func TestMetricsSnapshotFiguresCached(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	secret := metricsSecret(t, hn)
	w := map[string]string{"world": id}
	absent(t, samples(t, scrape(t, hn, secret)), "foreman_snapshot_last_timestamp_seconds", w)
	if _, err := hn.worlds.TakeSnapshot(id, "Manual", "alice"); err != nil {
		t.Fatal(err)
	}
	absent(t, samples(t, scrape(t, hn, secret)), "foreman_snapshot_last_timestamp_seconds", w)
	hn.clock.Advance(snapshotFiguresAge)
	one(t, samples(t, scrape(t, hn, secret)), "foreman_snapshot_last_timestamp_seconds", w)
}

// SPEC 24.3: one part that fails leaves only its own metrics out.
func TestMetricsFailingPartLeavesTheRest(t *testing.T) {
	hn := newHarness(t, nil)
	metricsWorld(t, hn, "Base", 10)
	hn.srv().metrics.activeWorlds = func(context.Context) ([]string, error) {
		return nil, fmt.Errorf("the store is gone")
	}
	all := samples(t, scrape(t, hn, metricsSecret(t, hn)))
	absent(t, all, "foreman_game_state", nil)
	one(t, all, "foreman_worlds", map[string]string{"state": "ready"})
	one(t, all, "foreman_data_volume_free_bytes", nil)
}

// SPEC 24.3: a scrape sends no RCON command, makes no Docker call and
// contacts nothing outside, with a game running on the fake.
func TestMetricsScrapeOnlyReads(t *testing.T) {
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}})
	up, rel := &scrapeUpdates{game: "2.1.30"}, &countingReleases{}
	var stopMonitor func()
	rig := &gameRig{fake: fake}
	hn := newHarnessDeps(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		c, stop := startController(t, fake.Host(), worlds, st, io.Discard, func(c *game.Config) { c.NoAutoPlayersRead = true })
		rig.ctrl, stopMonitor = c, stop
		return c
	}, func(d *Deps) { d.Updates, d.Releases = up, rel })
	rig.liveServer = newLiveServerFor(t, hn)
	rig.cookie = hn.signIn()
	id := rig.startRunning()
	if err := fake.Join(game.ContainerName(id), "carol"); err != nil {
		t.Fatal(err)
	}
	secret := metricsSecret(t, hn)
	// The monitor polls Docker and RCON by itself; with it stopped, any
	// call is the scrape's.
	stopMonitor()
	before := fake.State()
	rel.calls, up.soon = 0, 0
	all := samples(t, scrape(t, hn, secret))
	scrape(t, hn, secret)
	after := fake.State()
	if got := one(t, all, "foreman_game_state", map[string]string{"world": id, "state": "running"}); got != 1 {
		t.Errorf("running %v", got)
	}
	if len(after.Calls) != len(before.Calls) {
		t.Errorf("the scrape called Docker: %q", after.Calls[len(before.Calls):])
	}
	for i, c := range after.Containers {
		if i < len(before.Containers) && (len(c.Commands) != len(before.Containers[i].Commands) || c.RCONLogins != before.Containers[i].RCONLogins) {
			t.Errorf("the scrape used RCON on %s: %q", c.Name, c.Commands[len(before.Containers[i].Commands):])
		}
	}
	if rel.calls != 0 || up.soon != 0 {
		t.Errorf("the scrape reached outside: %d release calls, %d update checks", rel.calls, up.soon)
	}
}

// SPEC 24.10: the route label is the matched pattern or unmatched, never a
// path with an id or a query.
func TestMetricsRouteIsPattern(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.get("/worlds/zq7leakid/saves?secret=zq7leakquery", withCookie(c))
	hn.get("/no-such-zq7leakpath?x=zq7leakquery")
	hn.get(HealthPath + "?zq7leakquery=1")
	body := scrape(t, hn, metricsSecret(t, hn))
	if strings.Contains(body, "zq7leak") {
		t.Errorf("a path or query is in a label:\n%s", body)
	}
	all := samples(t, body)
	if len(find(all, "foreman_http_requests_total", map[string]string{"route": "GET " + HealthPath, "code": "200"})) != 1 {
		t.Error("no series for the health route's pattern")
	}
	if len(find(all, "foreman_http_requests_total", map[string]string{"route": "unmatched", "code": "404"})) != 1 {
		t.Error("no unmatched series")
	}
	for _, s := range find(all, "foreman_http_requests_total", nil) {
		if r := s.labels["route"]; r != "unmatched" && !strings.Contains(r, "/") {
			t.Errorf("route %q is not a pattern", r)
		}
	}
}

// SPEC 24.11, 14.8: a scrape holds no token, token name, RCON password,
// game password or world name. The world runs on the fake game with its
// game password in the server settings the product reads, and a player
// whose name holds that password is online: the scrape counts the player
// and names neither.
func TestMetricsScrapeLeaksNothing(t *testing.T) {
	rig := newGameRig(t, image21)
	hn := rig.harness
	ctx := context.Background()
	id, err := hn.worlds.Create(ctx, "Zq7 Secret Base", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("..", "savefile", "testdata", "2.1.24-no-space-age.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hn.worlds.Dirs().Worlds, id, world.SavesDir, "base.zip"), fixture, 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}
	if err := hn.store.SetActiveWorld(ctx, id, hn.clock.Now()); err != nil {
		t.Fatal(err)
	}
	const gamePW = "zq7-game-password" //nolint:gosec // a fake secret the test looks for
	setGamePassword(t, hn, id, gamePW)
	rcon, err := hn.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	rig.wantRedirectHome(rig.post(gamePath(id, "start"), url.Values{}))
	rig.waitPage(running)
	for _, p := range []string{"carol", gamePW + "_fan"} {
		if err := rig.fake.Join(game.ContainerName(id), p); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for st := rig.ctrl.Status(id); len(st.Online) != 2; st = rig.ctrl.Status(id) {
		rig.clock.Advance(time.Second)
		if time.Now().After(deadline) {
			t.Fatalf("the monitor never read both players: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	apiOnFor(t, hn)
	read, _ := apiToken(t, hn, aliceUser(t, hn), "Zq7 read token", auth.ScopeRead)
	apiReq(hn, http.MethodPost, toolPath("list_worlds"), "{}", bearer(read))
	secret := metricsSecret(t, hn)
	body := scrape(t, hn, secret)
	if !strings.Contains(body, `foreman_players_online{world="`+id+`"} 2`) {
		t.Errorf("the scrape does not count both players:\n%s", body)
	}
	if !strings.Contains(body, `player="carol"`) {
		t.Errorf("the ordinary player has no series:\n%s", body)
	}
	for _, s := range []string{secret, read, auth.TokenPrefix, "Prometheus scraper", "Zq7", rcon.Reveal(), gamePW, "_fan", game.Mask} {
		if s != "" && strings.Contains(body, s) {
			t.Errorf("the scrape holds %q", s)
		}
	}
}

// SPEC 24.6: tool calls count by tool, scope and result, over MCP and the
// REST API alike; a made-up tool name is never a label.
func TestMetricsAPICalls(t *testing.T) {
	hn := newHarness(t, nil)
	apiOnFor(t, hn)
	read, _ := apiToken(t, hn, aliceUser(t, hn), "Script", auth.ScopeRead)
	count := func(tool string, r telemetry.APIResult) float64 {
		return telemetry.Read("foreman_api_calls_total", map[string]string{"tool": tool, "scope": auth.ScopeRead, "result": string(r)})
	}
	ok, unknown := count("list_worlds", telemetry.APIOK), count("unknown", telemetry.APIRefused)
	if rec := apiReq(hn, http.MethodPost, toolPath("list_worlds"), "{}", bearer(read)); rec.Code != http.StatusOK {
		t.Fatalf("list_worlds: %d %q", rec.Code, rec.Body)
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"zq7_made_up","arguments":{}}}`
	r := httptest.NewRequest(http.MethodPost, PathMCP, strings.NewReader(call))
	r.Header = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}, "Authorization": {"Bearer " + read}}
	hn.serve(r)
	if got := count("list_worlds", telemetry.APIOK) - ok; got != 1 {
		t.Errorf("list_worlds ok counted %v times", got)
	}
	if got := count("unknown", telemetry.APIRefused) - unknown; got != 1 {
		t.Errorf("the made-up tool counted %v times as unknown", got)
	}
	if telemetry.Read("foreman_api_calls_total", map[string]string{"tool": "zq7_made_up", "scope": auth.ScopeRead, "result": "refused"}) != 0 {
		t.Error("a made-up tool name became a label")
	}
}

// mcpFail's fault text is what toolCallResult counts as an error.
func TestToolCallResultFault(t *testing.T) {
	hn := newHarness(t, nil)
	err := hn.srv().mcpFail("read the worlds", fmt.Errorf("disk on fire"))
	if !strings.HasPrefix(err.Error(), mcpFaultText) {
		t.Errorf("mcpFail says %q, which does not start with %q", err, mcpFaultText)
	}
}

// SPEC 24.6: refused sign-ins count by reason.
func TestMetricsSigninRefused(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	read := func(r telemetry.SigninReason) float64 {
		return telemetry.Read("foreman_signin_refused_total", map[string]string{"reason": string(r)})
	}
	pw, limited := read(telemetry.SigninPassword), read(telemetry.SigninRateLimited)
	for range auth.LimitPerUsername {
		hn.post(PathSignIn, signInForm("alice", "wrong password here"))
	}
	if rec := hn.post(PathSignIn, signInForm("alice", "wrong password here")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after the limit: %d", rec.Code)
	}
	if got := read(telemetry.SigninPassword) - pw; got != auth.LimitPerUsername {
		t.Errorf("password refusals %v, want %d", got, auth.LimitPerUsername)
	}
	if got := read(telemetry.SigninRateLimited) - limited; got != 1 {
		t.Errorf("rate-limited refusals %v, want 1", got)
	}
}

// SPEC 24.6: trusted headers from a game network count once per refused
// request, though a long route checks the sign-in twice.
func TestMetricsSigninHeaderNetworkCountsOnce(t *testing.T) {
	hn := headerHarnessWithGame(t, "headers", gameNets("10.0.1.0/24"))
	read := func() float64 {
		return telemetry.Read("foreman_signin_refused_total", map[string]string{"reason": string(telemetry.SigninHeaderNetwork)})
	}
	for _, path := range []string{worldURL(PathGameEvents, "w1"), PathWorlds} {
		before := read()
		if rec := hn.get(path, asPeer("10.0.1.200:4000")...); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		if got := read() - before; got != 1 {
			t.Errorf("%s: counted %v times, want 1", path, got)
		}
	}
}

// Both fault texts, mcpFail's and mcpWorldFail's, count as errors; a
// refusal the worlds word counts as refused.
func TestToolCallResultFaultFromBoth(t *testing.T) {
	hn := newHarness(t, nil)
	s := hn.srv()
	result := func(err error) telemetry.APIResult {
		return toolCallResult(&mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, false)
	}
	fault := fmt.Errorf("disk on fire")
	if got := result(s.mcpFail("read the worlds", fault)); got != telemetry.APIError {
		t.Errorf("mcpFail fault: %v", got)
	}
	if got := result(s.mcpWorldFail("rename the world", fault)); got != telemetry.APIError {
		t.Errorf("mcpWorldFail fault: %v", got)
	}
	if got := result(s.mcpWorldFail("rename the world", fs.ErrNotExist)); got != telemetry.APIRefused {
		t.Errorf("mcpWorldFail no such world: %v", got)
	}
}

// SPEC 24.6: a state's seconds come from the clock the controller stamps
// StateSince with.
func TestMetricsStateSecondsUseServerClock(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	hn.srv().metrics.status = func(string) game.Status {
		return game.Status{World: id, State: game.StateRunning, StateSince: hn.clock.Now().Add(-90 * time.Second)}
	}
	if got := one(t, samples(t, scrape(t, hn, metricsSecret(t, hn))), "foreman_game_state_seconds", map[string]string{"world": id}); got != 90 {
		t.Errorf("state seconds %v, want 90", got)
	}
}

// SPEC 24.3: a folder walk that hangs ends with the scrape's bound and
// leaves only its own metrics out; a scrape waiting behind it gives up too,
// and the next walk runs once the lock is free.
func TestMetricsStuckWalkEnds(t *testing.T) {
	hn := newHarness(t, nil)
	metricsWorld(t, hn, "Base", 10)
	secret := metricsSecret(t, hn)
	c := hn.srv().metrics
	c.wait = 100 * time.Millisecond
	normal := c.walk
	release := make(chan struct{})
	c.walk = func(ctx context.Context, m *world.Manager, now time.Time) *folderFigures {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return normal(ctx, m, now)
	}
	done := make(chan []sample, 2)
	for range 2 {
		go func() { done <- samples(t, scrape(t, hn, secret)) }()
	}
	for range 2 {
		select {
		case all := <-done:
			absent(t, all, "foreman_worlds", map[string]string{"state": "ready"})
			one(t, all, "foreman_data_volume_free_bytes", nil)
		case <-time.After(5 * time.Second):
			t.Fatal("a scrape waited on the stuck walk")
		}
	}
	close(release)
	one(t, samples(t, scrape(t, hn, secret)), "foreman_worlds", map[string]string{"state": "ready"})
}

// SPEC 24.3: a snapshot count that fails leaves both snapshot metrics out,
// and names each in the log, so the timestamp never just disappears.
func TestMetricsSnapshotFailureLogsBoth(t *testing.T) {
	hn := newHarness(t, nil)
	id := metricsWorld(t, hn, "Base", 10)
	if _, err := hn.worlds.TakeSnapshot(id, "Manual", "alice"); err != nil {
		t.Fatal(err)
	}
	c := hn.srv().metrics
	normal := c.walk
	c.walk = func(ctx context.Context, m *world.Manager, now time.Time) *folderFigures {
		f := normal(ctx, m, now)
		f.snapErr = fmt.Errorf("the snapshots folder is unreadable")
		return f
	}
	mark := len(hn.logs.String())
	all := samples(t, scrape(t, hn, metricsSecret(t, hn)))
	w := map[string]string{"world": id}
	absent(t, all, "foreman_snapshot_last_timestamp_seconds", w)
	absent(t, all, "foreman_snapshots_bytes", w)
	one(t, all, "foreman_worlds", map[string]string{"state": "ready"})
	logs := hn.logs.String()[mark:]
	for _, name := range []string{"foreman_snapshot_last_timestamp_seconds", "foreman_snapshots_bytes"} {
		if !strings.Contains(logs, name) {
			t.Errorf("the log does not name %s's failure:\n%s", name, logs)
		}
	}
}

// SPEC 12.6, 24.6: the game-network refusal is counted for a request that
// carries trusted headers, in or out of the group, from a game range or
// while the ranges are unknown; never for one without headers or from
// outside the ranges.
func TestMetricsSigninHeaderNetworkCountsWhen(t *testing.T) {
	read := func() float64 {
		return telemetry.Read("foreman_signin_refused_total", map[string]string{"reason": string(telemetry.SigninHeaderNetwork)})
	}
	outside := []func(*http.Request){withPeer("10.0.1.200:4000"), withHeader("X-Authentik-Username", "alice"), withHeader("X-Authentik-Groups", "staff")}
	for _, c := range []struct {
		what string
		nets fakeNets
		req  []func(*http.Request)
		want float64
	}{
		{"game range", gameNets("10.0.1.0/24"), asPeer("10.0.1.200:4000"), 1},
		{"game range, outside the group", gameNets("10.0.1.0/24"), outside, 1},
		{"ranges unknown", fakeNets{}, asPeer(peerProxy), 1},
		{"game range, no headers", gameNets("10.0.1.0/24"), []func(*http.Request){withPeer("10.0.1.200:4000")}, 0},
		{"the proxy", gameNets("10.0.1.0/24"), asPeer(peerProxy), 0},
	} {
		hn := headerHarnessWithGame(t, "headers", c.nets)
		before := read()
		hn.get(PathWorlds, c.req...)
		if got := read() - before; got != c.want {
			t.Errorf("%s: counted %v, want %v", c.what, got, c.want)
		}
	}
}
