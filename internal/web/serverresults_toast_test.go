package web

import (
	"bufio"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/releases"
)

// SPEC 10.3, 17.21; DESIGN 6, "Toasts": an update of the active world that
// ends at once has its toast sent to the asking page's live stream before the
// browser follows the answer. The Server page the answer sends the admin to
// follows that own action, so it still shows the toast, once.
func TestQuickUpdateToastShowsAfterItsOwnAction(t *testing.T) {
	rel := &fakeReleases{versions: []string{newVersion}, latest: releases.Latest{Stable: newVersion}}
	g := newUpdateRig(t, rel)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	events := bufio.NewReader(resp.Body)
	rep := g.post(updateURL(id), url.Values{"game_version": {newVersion}, "countdown": {"0"}})
	g.wantRedirectTo(PathServerResult, rep)
	key := ""
	for key == "" {
		name, data, err := readEvent(t, events)
		if err != nil {
			t.Fatalf("the stream ended before the update's toast: %v", err)
		}
		if i := strings.Index(data, `data-toast-key="done.`); name == "toast" && i >= 0 {
			key = data[i : i+strings.Index(data[i+len(`data-toast-key="`):], `"`)+len(`data-toast-key="`)]
		}
	}

	g.wantContains("the load after the update", g.get(rep.Header.Get("Location")), key)
	for _, path := range []string{PathServerResult, PathServer} {
		g.wantMissing(path, g.get(path), key)
	}
}

// SPEC 8.13, 17.21; DESIGN 8.12: a player action ends before its answer
// does, and its toast is kept for the admin, not sent to the asking page's
// stream, so the page the answer sends the admin to shows it, once.
func TestPlayerActionToastShowsAfterItsOwnAction(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startRunning()

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	g.wantRedirectTo(PathServer, g.post(playerPath(id, "promote"), url.Values{"name": {"carol"}}))
	g.wantContains("the load after the action", g.get(PathServer), "data-toast", "carol is now an admin of Base.")
	g.wantMissing("the next load", g.get(PathServer), "carol is now an admin of Base.")
}
