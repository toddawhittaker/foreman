package web

import (
	"bufio"
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 21.4, 7.2: server_status gives the game version the Server page
// shows: a stopped world's own, and after its update the new one.
func TestMCPStatusGivesAStoppedWorldsVersion(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Base", fixtureNoSA, false)
	u, _, err := g.store.UserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	turnMCPOn(t, g.harness)
	secret, _ := apiToken(t, g.harness, u, "Claude", auth.ScopeRead)
	cs := mcpConnect(t, g.url, secret)

	if _, out := call(t, cs, "server_status", map[string]any{"world_id": id}); out["game_version"] != oldVersion {
		t.Errorf("stopped world: %s, want game_version %s", asJSON(out), oldVersion)
	}
	g.addImage(newVersion)
	g.wantRedirectTo("/", g.post(updateURL(id), url.Values{"game_version": {newVersion}}))
	if err := g.waitResult(id, game.AuditUpdate); err != nil {
		t.Fatal(err)
	}
	if _, out := call(t, cs, "server_status", map[string]any{"world_id": id}); out["game_version"] != newVersion {
		t.Errorf("after the update: %s, want game_version %s", asJSON(out), newVersion)
	}
}

// SPEC 16.3, 7.2: a live Server page shows the version the world has once
// an operation ends, not the one it had when the stream opened.
func TestLiveServerPageShowsTheVersionAfterAnUpdate(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	for seen := 0; seen < len(liveRegions); seen++ {
		if _, _, err := readEvent(t, r); err != nil {
			t.Fatal(err)
		}
	}
	g.wantRedirectTo("/", g.post(updateURL(id), url.Values{"game_version": {newVersion}}))
	// The stream's renders are read on their own, so a missing version
	// fails after a wait rather than hanging.
	facts := make(chan string)
	go func() {
		defer close(facts)
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				return
			}
			if name == "facts" {
				facts <- data
			}
		}
	}()
	want := "<code>" + newVersion + "</code>"
	deadline := time.After(15 * time.Second)
	last := ""
	for {
		select {
		case data, open := <-facts:
			if !open {
				t.Fatalf("the stream ended before the facts showed %s:\n%s", newVersion, last)
			}
			if strings.Contains(data, want) {
				return
			}
			last = data
		case <-deadline:
			t.Fatalf("the facts never showed %s:\n%s", newVersion, last)
		}
	}
}
