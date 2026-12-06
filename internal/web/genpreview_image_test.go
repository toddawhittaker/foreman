package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 5.6, 17.9: a preview refused because the game image is missing
// offers the image's download, for the version the preview needs: the
// world's. The button posts to the world's own download, from a form of its
// own outside the map form, with script and without.
func TestPreviewWithoutTheImageOffersItsDownload(t *testing.T) {
	hn := newGenerateHarness(t, &fakePreviewer{err: game.ErrPreviewImageMissing})
	c := hn.signIn()
	id := newMapWorld(t, hn, c)
	pull := `<form method="post" action="` + worldPath(id) + `/pull-image" id="preview-image-pull" hidden></form>`
	button := `<button type="submit" class="button" form="preview-image-pull" id="preview-image-download">Download game image</button>`
	page := hn.postLong(PathGeneratePreview, generateForm(previewWorldField, id, "seed", "9"), c).Body.String()
	for _, want := range []string{"the game image for Factorio 2.0.77 is not downloaded here", pull, button} {
		if !strings.Contains(page, want) {
			t.Errorf("the page without script lacks %q:\n%s", want, page)
		}
	}
	if at := strings.Index(page, `id="generate-form"`); at < 0 || strings.Contains(page[at:at+strings.Index(page[at:], "</form>")], `id="preview-image-pull"`) {
		t.Error("the download's form is inside the map form")
	}
	if p := newMapFormPage(hn, id, c).Body.String(); !strings.Contains(p, pull) {
		t.Errorf("step 4 lacks the download's form for the script's preview:\n%s", p)
	}
	frag := hn.postLong(PathGeneratePreview, generateForm(previewWorldField, id, "seed", "9", "auto", "1"), c, withHeader("HX-Request", "true")).Body.String()
	if !strings.Contains(frag, button) {
		t.Errorf("the script's preview lacks the button:\n%s", frag)
	}
	// Another failure offers no download.
	hn2 := newGenerateHarness(t, &fakePreviewer{err: game.ErrPreviewBusy})
	c2 := hn2.signIn()
	id2 := newMapWorld(t, hn2, c2)
	if body := hn2.postLong(PathGeneratePreview, generateForm(previewWorldField, id2, "seed", "9"), c2).Body.String(); strings.Contains(body, "preview-image-download") {
		t.Errorf("a busy preview offers the download:\n%s", body)
	}
}

// SPEC 3.7, 17.9: the image download of a world that is not the active one
// shows on that world's page, since the Server page shows only the active
// world; the active world's still shows on the Server page.
func TestImageDownloadOfAnotherWorldGoesToItsPage(t *testing.T) {
	g := newModsRig(t, false)
	active := g.world20("Active")
	id := g.unfinished20("Fresh")
	g.wantRedirectTo(worldPath(id), g.post(gamePath(id, "pull-image"), url.Values{}))
	g.wantRedirectTo(PathServerResult, g.post(gamePath(active, "pull-image"), url.Values{}))
	if rep := g.do(http.MethodGet, worldPath(id), nil, http.Header{"Cookie": {g.cookie.String()}}); rep.StatusCode != http.StatusOK {
		t.Errorf("the world's page: %d", rep.StatusCode)
	}
}
