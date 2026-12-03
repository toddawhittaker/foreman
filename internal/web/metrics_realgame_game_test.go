//go:build game

package web

// The telemetry gate against real factoriotools/factorio containers, over
// HTTP with a real metrics token (SPEC 18.14, 24). With auto_pause off the
// scrape shows the world running, its ticks rising and its UPS near 60
// within 60 s of InGame, and the container's CPU and memory; a snapshot
// adds one to the operation histogram's snapshot count; a docker kill adds
// one crash and reads crashed. With auto_pause on and nobody online the
// game reads paused, without UPS, and its ticks and plain /time stand
// still. The game's log holds no Lua command, and neither the scrape nor
// Foreman's log holds a secret. Run by `make test-game` after the game
// package, one package at a time (they share the game's UDP port), or
// alone with `go test -tags game -run TestRealGameMetrics ./internal/web/`;
// `make verify` runs neither.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

var metricsGameVersions = []string{"1.1.110", "2.0.77", "2.1.24"}

// luaCommand matches a Lua console command in a game log line (SPEC 8.15).
var luaCommand = regexp.MustCompile(`(^|[\s:(])/(c|sc|silent-command|command|measured-command)(\s|$)`)

func TestRealGameMetrics(t *testing.T) {
	only := os.Getenv("FOREMAN_TEST_GAME_TAG")
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range metricsGameVersions {
		if only != "" && !strings.HasPrefix(v, only) {
			continue
		}
		if _, err := dc.InspectImage(context.Background(), game.ImageRef(v)); err != nil {
			t.Fatalf("the game image %s is not on this host (%v). Pull it with docker pull, then run again", v, err)
		}
		t.Run("v"+v, func(t *testing.T) { runMetricsGate(t, dc, v) })
	}
}

// metricsGate is one version's run: a live Foreman over a real game.
type metricsGate struct {
	t      *testing.T
	ls     *liveServer
	ctrl   *game.Controller
	dc     *docker.Client
	id     string
	secret string
	logs   *syncBuffer
	alice  game.Actor
}

// get sends one request with secret as its bearer token, when it is not
// empty. Each moves the server's clock on a second, so the token's 120
// requests a minute (SPEC 24.2) never refuse the polling here.
func (g *metricsGate) get(method, path, secret, body string) (int, string) {
	g.t.Helper()
	g.ls.clock.Advance(time.Second)
	req, err := http.NewRequest(method, g.ls.url+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if path == PathMCP {
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	resp, err := g.ls.client.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// scrape reads /metrics over HTTP with the metrics token.
func (g *metricsGate) scrape() (string, []sample) {
	g.t.Helper()
	code, body := g.get(http.MethodGet, PathMetrics, g.secret, "")
	if code != http.StatusOK {
		g.t.Fatalf("scrape: %d %q", code, body)
	}
	return body, samples(g.t, body)
}

// value is the world's sample of name with want, and whether it is there.
func (g *metricsGate) value(all []sample, name string, want map[string]string) (float64, bool) {
	labels := map[string]string{"world": g.id}
	for k, v := range want {
		labels[k] = v
	}
	got := find(all, name, labels)
	if len(got) != 1 {
		return 0, false
	}
	return got[0].value, true
}

// sum adds every sample of name with want, so a counter not yet counted
// reads 0.
func sum(all []sample, name string, want map[string]string) float64 {
	var n float64
	for _, s := range find(all, name, want) {
		n += s.value
	}
	return n
}

// waitScrape scrapes until ok holds, and fails after limit.
func (g *metricsGate) waitScrape(limit time.Duration, what string, ok func([]sample) bool) []sample {
	g.t.Helper()
	deadline := time.Now().Add(limit)
	for {
		body, all := g.scrape()
		if ok(all) {
			return all
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("after %s, %s is still not so:\n%s", limit, what, body)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// time sends plain /time over the console and parses its reply, as the
// monitor does (SPEC 8.15, 24.7).
func (g *metricsGate) time() (string, time.Duration) {
	g.t.Helper()
	_, reply, err := g.ctrl.Console(context.Background(), g.id, g.alice, "/time", "/time")
	if err != nil {
		g.t.Fatalf("/time: %v", err)
	}
	d, err := game.ParseTimeReply(reply)
	if err != nil {
		g.t.Fatalf("the /time reply %q does not parse: %v", reply, err)
	}
	return reply, d
}

// setSettings writes auto_pause and the game password into the world's
// server settings, keeping the rest.
func (g *metricsGate) setSettings(autoPause bool, gamePW string) {
	g.t.Helper()
	// The world's settings files live in its config folder.
	p := filepath.Join(g.ls.worlds.Dirs().Worlds, g.id, world.ConfigDir, world.ServerSettingsFile)
	doc := map[string]any{}
	b, err := os.ReadFile(p) //nolint:gosec // a test temp folder
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			g.t.Fatal(err)
		}
	case err != nil:
		g.t.Fatal(err)
	default:
		if err := json.Unmarshal(b, &doc); err != nil {
			g.t.Fatal(err)
		}
	}
	doc["auto_pause"], doc["game_password"] = autoPause, gamePW
	if b, err = json.Marshal(doc); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func runMetricsGate(t *testing.T, dc *docker.Client, version string) {
	g := &metricsGate{t: t, dc: dc, logs: &syncBuffer{}}
	logger := slog.New(telemetry.NewLogHandler(g.logs, false, &slog.HandlerOptions{Level: slog.LevelDebug}))
	makeGame := func(worlds *world.Manager, st *store.Store) *game.Controller {
		c, err := game.New(game.Config{
			Docker: dc, Worlds: worlds, Audit: st, Switches: st,
			HostDataDir: filepath.Dir(worlds.Dirs().Worlds), GameUID: os.Getuid(), GameGID: os.Getgid(),
			Log: logger,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { c.Run(ctx); close(done) }()
		t.Cleanup(func() { cancel(); <-done })
		g.ctrl = c
		return c
	}
	hn := newHarnessDeps(t, nil, makeGame, func(d *Deps) { d.Log = logger })
	g.ls = newLiveServerFor(t, hn)
	u := addTestUser(t, hn)
	g.alice = game.Actor{UserID: u.ID, Username: u.Username}
	apiOnFor(t, hn)
	g.secret, _ = apiToken(t, hn, u, "Prometheus", auth.ScopeMetrics)
	admin, _ := apiToken(t, hn, u, "Admin", auth.ScopeAdmin)
	operate, _ := apiToken(t, hn, u, "Operate", auth.ScopeOperate)
	const gamePW = "metrics-gate-game-password" //nolint:gosec // a fake secret the test looks for

	ctx := context.Background()
	id, err := hn.worlds.Generate(ctx, world.NewWorld{Name: "metrics-realgame " + version, GameVersion: version})
	if err != nil {
		t.Fatal(err)
	}
	g.id = id
	if !strings.HasPrefix(game.ContainerName(id), "foreman-metrics-realgame-") {
		t.Fatalf("container name %s is not recognisable as this test's", game.ContainerName(id))
	}
	t.Cleanup(func() {
		_ = g.ctrl.Stop(context.Background(), id, g.alice, game.StopOptions{})
		if err := dc.RemoveContainer(context.Background(), game.ContainerName(id), true); err != nil && !strings.Contains(err.Error(), "not found") && !strings.Contains(err.Error(), "No such container") {
			t.Errorf("could not remove test container: %v", err)
		}
	})
	rcon, err := hn.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	var bodies strings.Builder

	// SPEC 24.2: no token 401, an admin token 403, and the metrics token
	// 403 on /mcp and /api/, with both turned on.
	for _, c := range []struct {
		what, method, path, secret, body string
		want                             int
	}{
		{"no token", http.MethodGet, PathMetrics, "", "", http.StatusUnauthorized},
		{"admin token", http.MethodGet, PathMetrics, admin, "", http.StatusForbidden},
		{"metrics token on /mcp", http.MethodPost, PathMCP, g.secret, initMessage, http.StatusForbidden},
		{"metrics token on /api/", http.MethodGet, PathAPITools, g.secret, "", http.StatusForbidden},
		{"metrics token on an /api/ tool", http.MethodPost, toolPath("list_worlds"), g.secret, "{}", http.StatusForbidden},
	} {
		if code, body := g.get(c.method, c.path, c.secret, c.body); code != c.want {
			t.Errorf("%s: %d, want %d: %q", c.what, code, c.want, body)
		}
	}

	// With auto_pause off (SPEC 18.14).
	g.setSettings(false, gamePW)
	if err := g.ctrl.Start(ctx, id, g.alice, game.StartOptions{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if st := g.ctrl.Status(id); st.State != game.StateRunning {
		t.Fatalf("state %s; want running", st.State)
	}
	inGame := time.Now()
	var firstTicks float64
	haveFirst := false
	var ups []float64
	all := g.waitScrape(60*time.Second, "running with rising ticks and UPS 57 to 63", func(all []sample) bool {
		if v, _ := g.value(all, "foreman_game_state", map[string]string{"state": "running"}); v != 1 {
			return false
		}
		ticks, ok := g.value(all, "foreman_game_ticks", nil)
		if !ok {
			return false
		}
		if !haveFirst {
			firstTicks, haveFirst = ticks, true
		}
		u, ok := g.value(all, "foreman_game_ups", nil)
		if ok && (len(ups) == 0 || ups[len(ups)-1] != u) {
			ups = append(ups, u)
		}
		return ticks > firstTicks && ok && u >= 57 && u <= 63
	})
	t.Logf("in range %.0fs after InGame; UPS read %v", time.Since(inGame).Seconds(), ups)
	if p, _ := g.value(all, "foreman_game_paused", nil); p != 0 {
		t.Errorf("paused %v with auto_pause off", p)
	}
	if v, ok := g.value(all, "foreman_game_cpu_seconds_total", nil); !ok || v <= 0 {
		t.Errorf("CPU %v %v", v, ok)
	}
	if v, ok := g.value(all, "foreman_game_memory_bytes", nil); !ok || v <= 0 {
		t.Errorf("memory %v %v", v, ok)
	}
	// The research claim: plain /time answers in a form the parser knows on
	// this version (SPEC 8.15).
	if reply, d := g.time(); d <= 0 {
		t.Errorf("/time %q reads %v after the game ran", reply, d)
	}

	// SPEC 18.14: a snapshot adds 1 to the histogram's snapshot count.
	snapCount := map[string]string{"op": string(telemetry.OpSnapshot), "result": string(telemetry.ResultOK)}
	_, all = g.scrape()
	before := sum(all, "foreman_operation_duration_seconds_count", snapCount)
	if code, body := g.get(http.MethodPost, toolPath("take_snapshot"), operate,
		`{"world_id":"`+id+`","label":"metrics gate"}`); code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, body)
	}
	body, all := g.scrape()
	bodies.WriteString(body)
	if after := sum(all, "foreman_operation_duration_seconds_count", snapCount); after != before+1 {
		t.Errorf("snapshot count %v then %v, want one more", before, after)
	}

	// SPEC 18.14: a docker kill counts one crash and reads crashed.
	crashes := sum(all, "foreman_game_crashes_total", map[string]string{"world": id})
	lines = append(lines, g.ctrl.Lines(id)...)
	if err := dc.KillContainer(ctx, game.ContainerName(id), "SIGKILL"); err != nil {
		t.Fatalf("docker kill: %v", err)
	}
	g.waitScrape(60*time.Second, "the state crashed", func(all []sample) bool {
		v, _ := g.value(all, "foreman_game_state", map[string]string{"state": "crashed"})
		return v == 1
	})
	g.waitScrape(60*time.Second, "one more crash", func(all []sample) bool {
		return sum(all, "foreman_game_crashes_total", map[string]string{"world": id}) == crashes+1
	})
	// Docker does not restart a container killed through its API, so the
	// world stays crashed; the next start begins from there. Stop it only if
	// something brought it back.
	lines = append(lines, g.ctrl.Lines(id)...)
	if g.ctrl.Status(id).State == game.StateRunning {
		if err := g.ctrl.Stop(ctx, id, g.alice, game.StopOptions{}); err != nil {
			t.Fatalf("stop: %v", err)
		}
	}

	// With auto_pause on and nobody online (SPEC 18.14, 24.7).
	g.setSettings(true, gamePW)
	if err := g.ctrl.Start(ctx, id, g.alice, game.StartOptions{}); err != nil {
		t.Fatalf("start with auto_pause on: %v", err)
	}
	all = g.waitScrape(30*time.Second, "paused", func(all []sample) bool {
		v, _ := g.value(all, "foreman_game_paused", nil)
		_, ticks := g.value(all, "foreman_game_ticks", nil)
		return v == 1 && ticks
	})
	ticks, _ := g.value(all, "foreman_game_ticks", nil)
	reply1, d1 := g.time()
	// The monitor reads every 20 s; this spans at least one more reading.
	time.Sleep(25 * time.Second)
	reply2, d2 := g.time()
	if reply1 != reply2 || d1 != d2 {
		t.Errorf("/time moved while auto-paused: %q then %q", reply1, reply2)
	}
	if d1 <= 0 {
		t.Errorf("/time %q: the save the game loaded has no play time", reply1)
	}
	body, all = g.scrape()
	bodies.WriteString(body)
	if v, _ := g.value(all, "foreman_game_paused", nil); v != 1 {
		t.Errorf("paused %v, want 1", v)
	}
	if v, ok := g.value(all, "foreman_game_ups", nil); ok {
		t.Errorf("UPS %v while paused, want none", v)
	}
	if now, _ := g.value(all, "foreman_game_ticks", nil); now != ticks {
		t.Errorf("ticks %v then %v while paused", ticks, now)
	}
	if v, _ := g.value(all, "foreman_game_state", map[string]string{"state": "running"}); v != 1 {
		t.Errorf("running %v while paused, want 1", v)
	}
	lines = append(lines, g.ctrl.Lines(id)...)

	// SPEC 8.15, 18.14: the game was never sent Lua.
	for _, l := range lines {
		if luaCommand.MatchString(l) {
			t.Errorf("the game's log holds a Lua command: %q", l)
		}
	}
	// SPEC 14.8, 24.11: no secret in a scrape or in Foreman's log.
	for what, s := range map[string]string{
		"metrics token": g.secret, "admin token": admin, "operate token": operate,
		"RCON password": rcon.Reveal(), "game password": gamePW,
	} {
		if strings.Contains(bodies.String(), s) {
			t.Errorf("a scrape holds the %s", what)
		}
		if strings.Contains(g.logs.String(), s) {
			t.Errorf("Foreman's log holds the %s", what)
		}
	}
}
