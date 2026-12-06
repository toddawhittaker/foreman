package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 16.3, 17.9: a world page open while the world's game image
// downloads follows the download by itself: its activity block reloads, and
// when only the download was running, its end is swapped in place and read
// out, so nothing the admin typed elsewhere on the page is lost.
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
	g.wantContains("world page while downloading", page, `id="image-download"`,
		`hx-get="/worlds/plain?`+followQuery+`=download" hx-trigger="every 2s"`)
	g.wantMissing("world page while downloading", page, "Reload this page")
	poll := func(path string) reply {
		return g.do(http.MethodGet, path, nil, http.Header{"Cookie": {g.cookie.String()}, "HX-Request": {"true"}, "HX-Trigger": {worldActivityID}})
	}
	follow := "/worlds/plain?" + followQuery + "=download"
	if rep := poll(follow); rep.Header.Get("HX-Refresh") != "" {
		t.Error("the reload during the download asked for a page refresh")
	}

	g.fake.HoldPulls(false)
	if err := g.waitResult("plain", game.AuditImageDownload); err != nil {
		t.Fatal(err)
	}
	rep := poll(follow)
	if rep.Header.Get("HX-Refresh") != "" {
		t.Errorf("the end of a download alone reloaded the page: %v", rep.Header)
	}
	g.wantContains("the block after the download", rep.body,
		`<div hx-swap-oob="innerHTML:#announcer">The game image for Factorio 2.0.77 is downloaded.</div>`)
	tag := rep.body[strings.Index(rep.body, `id="world-activity"`):]
	tag = tag[:strings.Index(tag, ">")]
	if strings.Contains(tag, "hx-trigger") || strings.Contains(rep.body, `id="image-download"`) {
		t.Errorf("the block still polls or shows the note: %s", tag)
	}
	// A reload that follows an action, not only the download, still
	// reloads the page, so the version and rollback offer are current.
	if rep := poll("/worlds/plain"); rep.Header.Get("HX-Refresh") != "true" {
		t.Errorf("the reload after an action did not ask for a page refresh: %v", rep.Header)
	}
}
