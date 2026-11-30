package web

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

var (
	imageNew        = game.ImageRef(newVersion)
	updateNotFound  = &game.ImageDownloadError{Image: imageNew, NotFound: true, Err: &docker.APIError{Status: 404, Message: "manifest unknown"}}
	updatePullFault = &game.ImageDownloadError{Image: imageNew, Err: errors.New("toomanyrequests: rate limit")}
)

// retryUpdatePath is the update confirmation for the same version again.
func retryUpdatePath(id string) string {
	return updatePath(id) + "?" + url.Values{"game_version": {newVersion}}.Encode()
}

// SPEC 10.3, 17.9: an update whose image download failed says what to do
// next, with its control: Docker Hub having no image links the version
// picker; any other failure offers the same update again. The daemon's own
// text stays off the page, and the world's own page is not sent back to
// itself.
func TestUpdateDownloadFailureOffersTheNextStep(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		wants []string
	}{
		"no image": {updateNotFound, []string{
			"Foreman could not download " + imageNew + ": Docker Hub has no image with that version. ",
			`<a href="` + updatePath("base") + `" id="act-failure-next">Choose another version.</a>`}},
		"pull failed": {updatePullFault, []string{
			"Foreman could not download " + imageNew + ", so nothing changed. The details are in Foreman&#39;s log.",
			`<a href="` + strings.ReplaceAll(retryUpdatePath("base"), "&", "&amp;") + `" class="button" id="act-fix">Try the update to ` + newVersion + ` again</a>`}},
	} {
		p := serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditUpdate, Version: newVersion, Err: c.err}, true
		})
		html := fragmentHTML(t, p, "server-control")
		wantAll(t, name, html, c.wants...)
		wantNone(t, name, html, "manifest unknown", "rate limit", "on its page")
	}
}

// SPEC 10.3, 17.9: the same download failures of a world that is not
// active offer the same controls on the world's own page.
func TestUpdateOfAnInactiveWorldDownloadFailureOffersTheNextStep(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	srv := g.h.(*Handler).srv
	sum := world.Summary{ID: "bravo", Name: "Bravo", GameVersion: oldVersion}
	run := func(err error) runState {
		return runState{Ended: true, Result: actionResult{Action: game.AuditUpdate, Version: newVersion, Err: err}}
	}
	_, f := srv.updateOutcome(t.Context(), sum, run(updateNotFound))
	if f == nil || f.Next == nil || f.Next.Path != updatePath(sum.ID) || f.Fix != nil {
		t.Errorf("no image: %+v, want a link to %s", f, updatePath(sum.ID))
	} else if got := english(f.Message); strings.Contains(got, "on its page") {
		t.Errorf("no image: %q sends the admin to the page they are on", got)
	}
	_, f = srv.updateOutcome(t.Context(), sum, run(updatePullFault))
	if f == nil || f.Fix == nil || f.Fix.Path != retryUpdatePath(sum.ID) || f.Fix.Post {
		t.Errorf("pull failed: %+v, want a retry at %s", f, retryUpdatePath(sum.ID))
	}
}

// SPEC 10.3, 10.4, 17.9: an update that failed after it set the new
// version, as when the pre-start check fails after the stop, offers the
// rollback the "Before update" snapshot allows, as a success does. One that
// failed before, such as its download, offers no rollback of an earlier
// update.
func TestFailedUpdateAfterTheVersionOffersTheRollback(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Alpha", fixtureNoSA, false)
	g.addImage(newVersion)
	g.updateStopped(id, newVersion)
	runs := g.h.(*Handler).runs
	fail := func(version string, err error) {
		t.Helper()
		runs.runOn([]string{id}, false, func(context.Context) actionResult {
			return actionResult{Action: game.AuditUpdate, Version: version, Err: err}
		})
		if g.waitResult(id, game.AuditUpdate) == nil {
			t.Fatal("the stand-in update did not fail")
		}
	}
	afterCheck := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemSaveNewer,
		Save: "base.zip", SaveVersion: "2.1.30", GameVersion: newVersion, Text: "The save is newer."}}}}

	fail(newVersion, afterCheck)
	page := g.get(PathServer)
	g.wantContains("failed after the version", page, `id="act-undo-failed"`,
		`href="`+withReturn(rollbackPath(id), PathServer)+`"`, `id="act-undo-failed">Roll back to `,
		"Try to start again")

	// A refused update changed nothing, so it offers no rollback even when
	// its version matches the world's, as after another tab's update.
	fail(newVersion, game.Refusal(errors.New("the world is already on this version")))
	g.wantMissing("refused at the same version", g.get(PathServer), `id="act-undo-failed"`)

	fail("2.1.26", &game.ImageDownloadError{Image: game.ImageRef("2.1.26"), Err: errors.New("x")})
	g.wantMissing("failed before the version", g.get(PathServer), `id="act-undo-failed"`, rollbackPath(id))
}

// SPEC 10.3, 17.9: through the routes, an active world's update whose pull
// Docker Hub cannot serve lands on the Server page with the version picker
// linked, and one whose pull failed otherwise offers the same update again.
// Neither changed the world.
func TestUpdatePullFailureOnTheServerPage(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Alpha", fixtureNoSA, false)
	save := g.readSave(id)
	// The update began, so it is audited; the world is as it was.
	unchanged := func() {
		t.Helper()
		list, _ := g.worlds.Snapshots(id)
		if g.version(id) != oldVersion || !bytes.Equal(g.readSave(id), save) || len(list) != 0 {
			t.Errorf("a failed download changed the world: %s, %+v", g.version(id), list)
		}
	}

	g.fake.Daemon().FailPullNotFound(imageNew)
	if err := g.finished(g.post(updateURL(id), url.Values{"game_version": {newVersion}}), id, game.AuditUpdate); err == nil {
		t.Fatal("the update did not fail")
	}
	g.wantContains("no image", g.get(PathServerResult), "Docker Hub has no image with that version.",
		`<a href="`+updatePath(id)+`" id="act-failure-next">Choose another version.</a>`)
	unchanged()

	const other = "2.1.26"
	g.fake.Daemon().FailPull(game.ImageRef(other), "toomanyrequests: rate limit")
	if err := g.finished(g.post(updateURL(id), url.Values{"game_version": {other}}), id, game.AuditUpdate); err == nil {
		t.Fatal("the update did not fail")
	}
	retry := updatePath(id) + "?" + url.Values{"game_version": {other}}.Encode()
	page := g.get(PathServerResult)
	g.wantContains("pull failed", page, `<a href="`+retry+`" class="button" id="act-fix">Try the update to `+other+` again</a>`)
	g.wantMissing("pull failed", page, "rate limit")
	unchanged()
	// The offer opens the same update's confirmation, its version filled in.
	g.wantContains("retry", g.get(retry), `name="game_version_opened" value="`+other+`"`)
}

// SPEC 10.3, 10.4, 17.9: an update whose check before the start failed
// after it set the new version says the version was set, and tells the two
// ways on apart: keep the new version by fixing the world, or undo the
// update with the rollback, whose sentence matches its button. Nothing in
// it speaks of a start the admin never asked for.
func TestFailedUpdateCheckWordsTheUpdateAndItsRollback(t *testing.T) {
	afterCheck := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemSaveNewer,
		Save: "base.zip", SaveVersion: "2.1.30", GameVersion: newVersion, Text: "The save is newer."}}}}
	p := serverCase(game.StateStopped, func(p *ServerPage) {
		p.World.GameVersion = newVersion
		p.Result, p.HaveResult = actionResult{Action: game.AuditUpdate, Version: newVersion, Err: afterCheck}, true
		p.Rollback = &RollbackOffer{Snapshot: world.Snapshot{Name: "snap-1"}, Version: oldVersion, Path: rollbackPath("base")}
	})
	html := fragmentHTML(t, p, "server-control")
	wantAll(t, "after the version", html,
		" to Factorio "+newVersion+" but did not start it again:",
		"To undo the update, roll back to "+oldVersion+": that puts Factorio "+oldVersion+" back with the save from before the update.",
		`id="act-undo-failed">Roll back to `+oldVersion+`</a>`,
		"<strong>Note:</strong> Foreman refused the start after the update to Factorio "+newVersion+", for the reason above. To keep Factorio "+newVersion+", fix the world first, then try to start it again.",
		">Try to start again<")
	wantNone(t, "after the version", html, "did not update the game version", "refused the last start", "restore that snapshot")
}
