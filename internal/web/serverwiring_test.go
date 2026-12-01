package web

import (
	"bufio"
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game"
)

// The Server page's live parts and the results it links on (SPEC 7.6, 17.7,
// 17.9, DESIGN 7.1).

// SPEC 7.6: the stored result replaces the cancelled operation's stand-in.
// Once the cancelled run is over, a later snapshot or download, which clears
// the stored result without starting an operation, must not bring the
// message back.
func TestCancelPendingEndsWithTheRun(t *testing.T) {
	g := newGameRuns()
	defer g.close()

	g.markCancelled("w")
	if g.cancelPending("w") {
		t.Error("a cancel was pending with nothing running")
	}

	release := make(chan struct{})
	g.runOn([]string{"w"}, true, func(context.Context) actionResult {
		<-release
		return actionResult{Action: game.AuditStop, Err: game.ErrStopCancelled}
	})
	g.markCancelled("w")
	if !g.cancelPending("w") {
		t.Error("no cancel was pending while the cancelled run was still going")
	}
	close(release)
	waitRuns(t, func() bool { _, ok := g.result("w"); return ok })
	if g.cancelPending("w") {
		t.Error("the cancel was still pending after the run stored its result")
	}

	snapshot := make(chan struct{})
	g.runOn([]string{"w"}, true, func(context.Context) actionResult {
		<-snapshot
		return actionResult{Action: actionSnapshot}
	})
	if g.cancelPending("w") {
		t.Error("a snapshot after the cancel brought the cancelled message back")
	}
	close(snapshot)

	g.markCancelled("w")
	g.unmarkCancelled("w")
	if g.cancelPending("w") {
		t.Error("a cancel that did not happen stayed pending")
	}
}

// SPEC 7.6: after Cancel stop, taking a snapshot never shows the cancelled
// message again, during the snapshot or after it.
func TestSnapshotAfterCancelNeverShowsTheCancelledMessage(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.startGame(id)
	if err := g.fake.Join(game.ContainerName(id), "alice"); err != nil {
		t.Fatal(err)
	}
	g.waitPage(`<tr role="row" id="pr-alice" data-flip="alice">`)
	g.wantRedirectHome(g.post(gamePath(id, "stop"), url.Values{"countdown": {"120"}}))
	g.waitPage("Cancel stop")
	g.wantRedirectTo(PathServerResult, g.post(gamePath(id, "cancel-stop"), url.Values{}))
	g.waitPage("The stop was canceled.")

	g.wantRedirectTo(PathServerResult, g.post(gamePath(id, "take-snapshot"), url.Values{}))
	deadline := time.Now().Add(10 * time.Second)
	for {
		body := g.get(PathServer)
		g.wantMissing("page after the snapshot began", body, "was canceled")
		if strings.Contains(body, "Foreman took the snapshot") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the snapshot never finished:\n%s", body)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// DESIGN 6, "Toasts": the Done message is a toast, which never takes focus,
// and shows once: the loads after the one that showed it have none.
func TestDoneIsAToastThatTakesNoFocus(t *testing.T) {
	g := newGameRig(t, image21)
	g.newWorld("Base", fixtureNoSA, false)
	g.wantRedirectTo(PathServerResult, g.post(gamePath("base", "take-snapshot"), url.Values{}))
	body := g.waitPage("Foreman took the snapshot")
	g.wantContains("the first load", body, `<div class="toast toast--success" data-toast data-toast-key="done.`)
	g.wantMissing("the first load", body, "autofocus", "data-focus-result", "done-message")
	for _, path := range []string{PathServerResult, PathServer} {
		body := g.get(path)
		g.wantMissing(path, toastRegion(body), "data-toast")
		g.wantMissing(path, body, "Foreman took the snapshot")
	}
}

// DESIGN 6, "Toasts": Cancel stop answers once its action has ended, so the
// page that asked often has the cancel's toast by its live stream just
// before it follows the answer. The load after the admin's own action shows
// that toast all the same, and the loads after it show none.
func TestCancelToastShowsAfterItsOwnAction(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.startGame(id)
	if err := g.fake.Join(game.ContainerName(id), "alice"); err != nil {
		t.Fatal(err)
	}
	g.waitPage(`<tr role="row" id="pr-alice" data-flip="alice">`)
	g.wantRedirectHome(g.post(gamePath(id, "stop"), url.Values{"countdown": {"120"}}))
	g.waitPage("Cancel stop")

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	events := bufio.NewReader(resp.Body)
	g.wantRedirectTo(PathServerResult, g.post(gamePath(id, "cancel-stop"), url.Values{}))
	for {
		name, data, err := readEvent(t, events)
		if err != nil {
			t.Fatalf("the stream ended before the cancel's toast: %v", err)
		}
		if name == "toast" && strings.Contains(data, "The stop was canceled.") {
			break
		}
	}

	g.wantContains("the load after Cancel stop", g.get(PathServerResult), "data-toast-key=\"cancelled.", "The stop was canceled.")
	for _, path := range []string{PathServerResult, PathServer} {
		body := g.get(path)
		g.wantMissing(path, toastRegion(body), "data-toast")
		g.wantMissing(path, body, "The stop was canceled.")
	}
}

// DESIGN 6, "Toasts"; SPEC 3.7: an action's form posts in the background
// and swaps the page's <main> in place; its live stream stays open until the
// answer's page replaces it. A download
// that ends in that moment has its toast sent to the page being left. The
// load the answer sends the admin to still shows it, once (#985).
func TestDownloadToastShowsAfterItsOwnAction(t *testing.T) {
	g := newGameRig(t)
	id := g.newWorld("Base", fixtureNoSA, false)
	g.waitPage("Download game image")

	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	events := bufio.NewReader(resp.Body)
	rep := g.post(gamePath(id, "pull-image"), url.Values{})
	g.wantRedirectTo(PathServerResult, rep)
	for {
		name, data, err := readEvent(t, events)
		if err != nil {
			t.Fatalf("the stream ended before the download's toast: %v", err)
		}
		if name == "toast" && strings.Contains(data, "Base is ready to start.") {
			break
		}
	}

	g.wantContains("the load after the download", g.get(rep.Header.Get("Location")), `data-toast-key="download.`, "Downloaded "+image21+"; Base is ready to start.")
	for _, path := range []string{PathServerResult, PathServer} {
		body := g.get(path)
		g.wantMissing(path, toastRegion(body), "data-toast")
		g.wantMissing(path, body, "Base is ready to start.")
	}
}

// SPEC 17.9: a download Docker Hub has no image for links the page of the
// world whose game version is wrong; for a switch that is the world switched
// to. The raw text of the daemon stays off the page.
func TestNoImageFailureLinksTheWorldPage(t *testing.T) {
	notFound := &game.ImageDownloadError{Image: image20, NotFound: true, Err: &docker.APIError{Status: 404, Message: "manifest unknown"}}
	for name, c := range map[string]struct {
		res  actionResult
		path string
	}{
		"download": {actionResult{Action: game.AuditImageDownload, Err: notFound}, worldPath("base")},
		"switch":   {actionResult{Action: game.AuditSwitch, Err: notFound, Target: "other"}, worldPath("other")},
	} {
		p := serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = c.res, true
		})
		html := fragmentHTML(t, p, "server-control")
		wantAll(t, name, html,
			"Foreman could not download "+image20+": Docker Hub has no image with that version. ",
			`<a href="`+c.path+`" id="act-failure-next">Check the world&#39;s game version on its page.</a>`)
		wantNone(t, name, html, "manifest unknown")
		if got := english(resultAnnouncement(p)); !strings.Contains(got, "Check the world's game version on its page.") {
			t.Errorf("%s: announcement %q lacks the next step", name, got)
		}
	}
}

// The switch box a refused confirmation shows keeps the admin's choice: after
// "Switch, leave stopped", the changed page must not tick "Start after
// switching" again.
func TestChangedSwitchPageKeepsLeaveStopped(t *testing.T) {
	g := newGameRig(t, image21)
	a := g.newWorld("Alpha", fixtureNoSA, false)
	b := g.newWorld("Bravo", fixtureNoSA, false)

	// Shown running, stopped by the time it is confirmed: with no choice, a
	// running game is wanted running again.
	rep := g.post(switchPath(b), url.Values{"from": {a}, "running": {"1"}, "countdown": {"0"}})
	g.wantContains("no choice", rep.body, `name="start" value="1" checked`)

	rep = g.post(switchPath(b), url.Values{"from": {a}, "running": {"1"}, "countdown": {"0"}, "choice": {"stopped"}})
	g.wantContains("leave stopped", rep.body, `name="start" value="1"`, "changed since the page showed it")
	g.wantMissing("leave stopped", rep.body, `name="start" value="1" checked`)
}
