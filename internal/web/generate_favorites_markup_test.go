package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Step 1's chooser of favorites shows its choice's error once, under
// whichever stands, a list, the failure to read them, or none, and with a
// list the error ends the list's field (SPEC 5.12, DESIGN 7.2). Not reading
// the favorites is a failure, so it is an Error box with its word (DESIGN 7.3).
func TestGenerateFavoriteChooserMarkup(t *testing.T) {
	r := newTestRenderer(t)
	bad := i18n.M("worlds.generate.error.settings")
	for _, tc := range []struct {
		name string
		page GeneratePage
		// inField is whether the error sits in the list's field.
		inField bool
	}{
		{"list", GeneratePage{FavoritesOn: true, Favorites: []world.Favorite{{ID: "f1", Name: "One"}}}, true},
		{"unreadable", GeneratePage{FavoritesOn: true, FavoritesUnreadable: true}, false},
		{"none", GeneratePage{FavoritesOn: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.page
			p.Form = generateCase(func(f *GenerateForm) { f.FavoriteError = bad })
			_, body := renderIn(t, r, pageCase{tc.name, "todd", 400, p}, i18n.English)
			chooser := between(body, `id="favorite-chooser"`, `</form>`)
			if chooser == "" {
				t.Fatal("no chooser on the page")
			}
			if n := strings.Count(chooser, `id="favorite-choice-error"`); n != 1 {
				t.Fatalf("the choice's error shows %d times:\n%s", n, chooser)
			}
			field := regexp.MustCompile(`(?s)<div class="field">.*?id="favorite-choice-error".*?</p>\s*</div>`)
			if got := field.MatchString(chooser); got != tc.inField {
				t.Errorf("error in the list's field: %v, want %v:\n%s", got, tc.inField, chooser)
			}
			// No choice error, no paragraph.
			p.Form.FavoriteError = i18n.Msg{}
			_, clean := renderIn(t, r, pageCase{tc.name, "todd", 200, p}, i18n.English)
			if strings.Contains(clean, `id="favorite-choice-error"`) {
				t.Error("the choice's error shows with no error")
			}
		})
	}
	_, body := renderIn(t, r, pageCase{"unreadable", "todd", 200, GeneratePage{FavoritesOn: true, FavoritesUnreadable: true, Form: generateCase(nil)}}, i18n.English)
	box := regexp.MustCompile(`<div class="message message--error" id="favorite-chooser-unreadable">\s*<p><strong>Error:</strong> `)
	if !box.MatchString(body) || strings.Contains(body, "message--warning") {
		t.Errorf("the unreadable favorites are not an Error box:\n%s", between(body, `id="favorite-chooser"`, `</form>`))
	}
}
