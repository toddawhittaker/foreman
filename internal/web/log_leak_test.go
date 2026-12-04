package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/world"
)

// rawControl reports the first rune 15.4 says a log must not hold, other
// than the newline that ends each line.
func rawControl(s string) (rune, bool) {
	if !utf8.ValidString(s) {
		return utf8.RuneError, true
	}
	for _, r := range s {
		switch {
		case r == '\n':
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f,
			r == 0x061c, r == 0x200e, r == 0x200f,
			r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return r, true
		}
	}
	return 0, false
}

// SPEC 15.4, 14.20, 14.8: with Foreman's own log handler in either format,
// a sign-in with a password, requests carrying API tokens, a request path
// holding a newline and an escape, and a player who joins with an escape
// and bidirectional controls in the name leave a log that holds no secret,
// no raw control character and no line that was split in two.
func TestLogLeakNoSecretOrControl(t *testing.T) {
	for _, text := range []bool{false, true} {
		name := "json"
		if text {
			name = "text"
		}
		t.Run(name, func(t *testing.T) { runLogLeak(t, text) })
	}
}

func runLogLeak(t *testing.T, text bool) {
	out := &syncBuffer{}
	logger := slog.New(telemetry.NewLogHandler(out, text, &slog.HandlerOptions{Level: slog.LevelDebug}))
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}})
	rig := &gameRig{fake: fake}
	hn := newHarnessDeps(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		rig.ctrl, _ = startController(t, fake.Host(), worlds, st, io.Discard, func(c *game.Config) {
			c.Log = logger
			c.NoAutoPlayersRead = true
		})
		return rig.ctrl
	}, func(d *Deps) { d.Log = logger })
	rig.liveServer = newLiveServerFor(t, hn)

	const (
		gamePW  = "zqlog-game-password"        //nolint:gosec // a fake secret the test looks for
		wrongPW = "zqlog wrong password guess" //nolint:gosec // a fake secret the test looks for
		// A name the game's log line can carry: no whitespace, so the
		// newline goes in through the request path instead.
		player = "bob\x1b[31m\u202eevil\x7f\u0085"
		path   = "/zqlog-path%0Aforged%20level=ERROR%1B[2J"
	)
	if rec := hn.post(PathSignIn, signInForm("alice", wrongPW)); rec.Code == http.StatusSeeOther {
		t.Fatal("a wrong password signed in")
	}
	rig.cookie = hn.signIn()
	id := rig.newWorld("Zqlog Base", "2.1.24-no-space-age.zip", false)
	setGamePassword(t, hn, id, gamePW)
	rcon, err := hn.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	rig.wantRedirectHome(rig.post(gamePath(id, "start"), url.Values{}))
	rig.waitPage(running)
	// The second player's name is the game password (SPEC 14.8).
	for _, p := range []string{player, gamePW} {
		if err := fake.Join(game.ContainerName(id), p); err != nil {
			t.Fatal(err)
		}
	}

	apiOnFor(t, hn)
	read, _ := apiToken(t, hn, aliceUser(t, hn), "Zqlog read token", auth.ScopeRead)
	metrics := metricsSecret(t, hn)
	for _, tool := range []string{"list_worlds", "server_status"} {
		r := httptest.NewRequest(http.MethodPost, toolPath(tool)+"?token="+read, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+read)
		hn.serve(r)
	}
	scrape(t, hn, metrics)
	hn.get(PathMetrics + "?token=" + metrics)
	hn.get(path)

	deadline := time.Now().Add(15 * time.Second)
	for strings.Count(out.String(), "player joined") < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no player joined line:\n%s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	logs := out.String()

	for what, s := range map[string]string{
		"read token": read, "metrics token": metrics, "session cookie": rig.cookie.Value,
		"password": testPassword, "wrong password": wrongPW, "game password": gamePW,
		"RCON password": rcon.Reveal(),
	} {
		if strings.Contains(logs, s) {
			t.Errorf("the log holds the %s", what)
		}
	}
	if r, bad := rawControl(logs); bad {
		t.Errorf("the log holds the raw control %U", r)
	}
	// An escaped control means it was written as a control, not cleaned.
	for _, esc := range []string{`\u001b`, `\x1b`, `\u202e`, `\u007f`, `\x7f`, `\u0085`, `\r`} {
		if strings.Contains(logs, esc) {
			t.Errorf("the log holds the escaped control %s", esc)
		}
	}

	var joined, request int
	for line := range strings.SplitSeq(strings.TrimSuffix(logs, "\n"), "\n") {
		if !text {
			var doc map[string]any
			if err := json.Unmarshal([]byte(line), &doc); err != nil {
				t.Errorf("a line is not one JSON object: %q", line)
			}
		} else if !strings.HasPrefix(line, "time=") {
			t.Errorf("a line was split or forged: %q", line)
		}
		if strings.Contains(line, "player joined") {
			joined++
			if !strings.Contains(line, "bob\ufffd[31m\ufffdevil") && !strings.Contains(line, game.Mask) {
				t.Errorf("the player's name is not cleaned or masked in its field: %q", line)
			}
		}
		if strings.Contains(line, "zqlog-path") {
			request++
			if !strings.Contains(line, "zqlog-path\ufffdforged level=ERROR\ufffd[2J") {
				t.Errorf("the path is not cleaned in its field: %q", line)
			}
		}
	}
	if joined != 2 || request != 1 {
		t.Errorf("%d player joined lines and %d request lines for the forged path, want 2 and 1:\n%s", joined, request, logs)
	}
}
