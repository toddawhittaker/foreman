package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// leakMark is in every name this file makes up, so a scrape can be searched
// for any of them at once, whatever case it was written in.
const leakMark = "zqleak"

// setGamePassword adds game_password to the world's server settings, the
// file the game reads, keeping what is there.
func setGamePassword(t *testing.T, hn *harness, id, pw string) {
	t.Helper()
	p := filepath.Join(hn.worlds.Dirs().Worlds, id, world.ConfigDir, world.ServerSettingsFile)
	doc := map[string]any{}
	if b, err := os.ReadFile(p); err == nil { //nolint:gosec // a test temp folder
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
	}
	doc["game_password"] = pw
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// SPEC 24.11, 14.8: after a world has run on the fake game with every
// secret and name set to a known value, and been used through the pages,
// the REST API and a snapshot, a scrape holds none of them: no secret, no
// token or token name, no user name, and no world, save, mod or file name.
func TestMetricsLeakAfterAWorldRan(t *testing.T) {
	rig := newGameRig(t, image21)
	ctx := context.Background()
	const (
		userName  = "zqleak-operator"
		userPW    = "zqleak correct horse battery" //nolint:gosec // a fake secret the test looks for
		gamePW    = "zqleak-game-password"         //nolint:gosec // a fake secret the test looks for
		worldName = "Zqleak Secret Base"
		saveName  = "zqleak-secret-save.zip"
		modFile   = "zqleaksecretmod_1.0.0.zip"
		tokenName = "Zqleak scraper token" //nolint:gosec // a fake name the test looks for
		readName  = "Zqleak read token"
		snapLabel = "Zqleak snapshot label"
	)
	user := rig.addUser(userName, userPW)
	cookie := sessionCookie(rig.harness.post(PathSignIn, signInForm(userName, userPW)))
	if cookie == nil {
		t.Fatal("sign-in set no cookie")
	}

	id, err := rig.worlds.Create(ctx, worldName, "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(rig.worlds.Dirs().Worlds, id)
	fixture, err := os.ReadFile(filepath.Join("..", "savefile", "testdata", "2.1.24-no-space-age.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, world.SavesDir, saveName), fixture, 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}
	// A mod file the game does not load: only its name matters here.
	if err := os.WriteFile(filepath.Join(dir, world.ModsDir, modFile), []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	setGamePassword(t, rig.harness, id, gamePW)
	if err := rig.store.SetActiveWorld(ctx, id, rig.clock.Now()); err != nil {
		t.Fatal(err)
	}
	rcon, err := rig.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}

	rig.cookie = cookie
	rig.wantRedirectHome(rig.post(gamePath(id, "start"), url.Values{}))
	rig.waitPage(running)
	// A player named as a world secret, beside an ordinary one: the game
	// controls the names it reports (SPEC 14.8, 24.9).
	for _, p := range []string{"carol", gamePW} {
		if err := rig.fake.Join(game.ContainerName(id), p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rig.worlds.TakeSnapshot(id, snapLabel, userName); err != nil {
		t.Fatal(err)
	}

	apiOnFor(t, rig.harness)
	read, _ := apiToken(t, rig.harness, user, readName, auth.ScopeRead)
	for _, tool := range []string{"list_worlds", "server_status", "list_mods"} {
		r := httptest.NewRequest(http.MethodPost, toolPath(tool), strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+read)
		if rec := rig.serve(r); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", tool, rec.Code, rec.Body)
		}
	}
	secret, _ := apiToken(t, rig.harness, user, tokenName, auth.ScopeMetrics)

	// The monitor reads a new run at once; wait for that reading, so the
	// game gauges are in the scrape that is searched. Polling the status,
	// not /metrics, keeps within the token's 120 requests a minute
	// (SPEC 24.2).
	deadline := time.Now().Add(30 * time.Second)
	for st := rig.ctrl.Status(id); !st.TicksKnown || len(st.Online) != 2; st = rig.ctrl.Status(id) {
		// A reading taken before the joins is followed by another once its
		// interval passes.
		rig.clock.Advance(time.Second)
		if time.Now().After(deadline) {
			t.Fatalf("the monitor never read the game: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	body := scrape(t, rig.harness, secret)
	if !strings.Contains(body, `foreman_game_ticks{world="`+id+`"}`) {
		t.Fatalf("the scrape has no game ticks:\n%s", body)
	}
	if !strings.Contains(body, `foreman_players_online{world="`+id+`"} 2`) {
		t.Errorf("the scrape does not count both players:\n%s", body)
	}
	if !strings.Contains(body, `foreman_game_state{state="running",world="`+id+`"} 1`) {
		t.Fatalf("the world is not running in the scrape:\n%s", body)
	}

	forbidden := map[string]string{
		"metrics token":    secret,
		"read token":       read,
		"token prefix":     auth.TokenPrefix,
		"session cookie":   cookie.Value,
		"RCON password":    rcon.Reveal(),
		"game password":    gamePW,
		"user password":    userPW,
		"another password": testPassword,
		"world name":       worldName,
		"save name":        strings.TrimSuffix(saveName, ".zip"),
		"mod file":         strings.TrimSuffix(modFile, ".zip"),
		"user name":        userName,
		"signed-in alice":  "alice",
		"world folder":     rig.worlds.Dirs().Worlds,
	}
	for what, s := range forbidden {
		if s != "" && strings.Contains(body, s) {
			t.Errorf("the scrape holds the %s %q", what, s)
		}
	}
	// The id is made from the name (SPEC 5.2) and is the world label
	// (SPEC 24.5), so it is the one place the mark may show.
	if strings.Contains(strings.ToLower(strings.ReplaceAll(body, `world="`+id+`"`, "")), leakMark) {
		t.Errorf("the scrape holds a made-up name or secret marked %q:\n%s", leakMark, body)
	}
}
