package web

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/resource"
)

// SPEC 5.6: a two-planet preview names the planets drawn, the ones whose
// amounts are counted for these settings, and the pictures of about one
// color, all from the same preview.
func TestTwoPlanetPreviewView(t *testing.T) {
	cat := cerysCatalogue()
	cat.Planets = slices.DeleteFunc(cat.Planets, func(p mapgen.Planet) bool { return p.Name != "nauvis" && p.Name != "cerys" })
	hn := newGenerateHarness(t, &fakePreviewer{png: solidPNG(t, 64, false)})
	c := hn.signIn()
	withWorldCatalogue(t, cat, nil)
	id, err := hn.worlds.Create(t.Context(), "Modded", "2.1.24", true)
	if err != nil {
		t.Fatal(err)
	}
	if rec := hn.postLong(PathGeneratePreview, worldPreviewForm(id), c); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	store := hn.h.(*Handler).srv.previews
	var user int64
	var e previewEntry
	store.mu.Lock()
	for u, en := range store.byUser {
		user, e = u, *en
	}
	store.mu.Unlock()
	if _, err := store.addResources(user, e.key, e.name, e.seed, "nauvis", resource.Result{Planet: "nauvis"}); err != nil {
		t.Fatal(err)
	}
	rec := hn.postLong(PathGeneratePreview, worldPreviewForm(id), c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-counted-planets="nauvis"`,
		`data-planets="nauvis cerys"`,
		`Almost all one color: Nauvis, <span translate="no">Cerys</span></p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the view lacks %q:\n%s", want, body)
		}
	}
}
