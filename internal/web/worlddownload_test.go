package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 7.6, 17.9: a world page open while the world's game image downloads
// follows the download by itself: its activity block reloads, and when the
// download ends the page reloads whole, so the note goes without the admin
// reloading.
func TestWorldPageFollowsItsImageDownload(t *testing.T) {
	g := newImportRig(t, nil)
	g.fake.HoldPulls(true)
	t.Cleanup(func() { g.fake.HoldPulls(false) })
	g.inboxSave("plain", "2.0.77-no-space-age.zip")
	g.wantRedirectTo("/worlds/plain?imported=1", g.post(PathImportFolder, url.Values{"folder": {"plain"}, "name": {"Plain"}, "download": {"on"}}))

	page := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if page = g.get("/worlds/plain"); strings.Contains(page, `id="image-download"`) {
			break
		}
	}
	g.wantContains("world page while downloading", page, `id="image-download"`, `hx-trigger="every 2s"`)
	g.wantMissing("world page while downloading", page, "Reload this page")
	poll := func() reply {
		return g.do(http.MethodGet, "/worlds/plain", nil, http.Header{"Cookie": {g.cookie.String()}, "HX-Request": {"true"}, "HX-Trigger": {worldActivityID}})
	}
	if rep := poll(); rep.Header.Get("HX-Refresh") != "" {
		t.Error("the reload during the download asked for a page refresh")
	}

	g.fake.HoldPulls(false)
	if err := g.waitResult("plain", game.AuditImageDownload); err != nil {
		t.Fatal(err)
	}
	if rep := poll(); rep.Header.Get("HX-Refresh") != "true" {
		t.Errorf("the reload after the download did not ask for a page refresh: %v", rep.Header)
	}
	g.wantMissing("world page after the download", g.get("/worlds/plain"), `id="image-download"`, `hx-trigger="every`)
}
