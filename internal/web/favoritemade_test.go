package web

import (
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// The world page after a favorite is made (SPEC 5.12, DESIGN 7.3). With
// nothing to note the page holds only the way to the favorites, since the
// toast says it was made; when something is left out the note starts with
// its word and lists it.
func TestFavoriteMadeBox(t *testing.T) {
	r := newTestRenderer(t)
	page := func(made FavoriteMade) string {
		_, body := render(t, r, pageCase{status: 200, user: "todd", page: WorldPage{
			World: world.Summary{ID: "base", Name: "Base"}, CanFavorite: true, FavMade: &made,
		}})
		return body
	}

	body := page(FavoriteMade{Name: "Club"})
	if strings.Contains(body, `id="favorite-made"`) {
		t.Errorf("a note with nothing to say is shown:\n%s", section(body, "favorite-heading"))
	}
	if !strings.Contains(body, `id="act-favorites"`) {
		t.Error("the link to the favorites is missing when nothing is left out")
	}

	for name, made := range map[string]FavoriteMade{
		"left out":    {Name: "Club", LeftOut: []string{"mylocal"}},
		"default map": {Name: "Club", DefaultMap: true},
		"both":        {Name: "Club", LeftOut: []string{"mylocal"}, DefaultMap: true},
	} {
		body := page(made)
		box := section(body, `id="favorite-made"`)
		if box == "" {
			t.Errorf("%s: no note", name)
			continue
		}
		box, _, _ = strings.Cut(box, `id="act-favorites"`)
		_, box, _ = strings.Cut(box, ">")
		if words := text(box); !strings.HasPrefix(words, "Note:") {
			t.Errorf("%s: the note does not start with its word: %q", name, words)
		}
		if strings.Count(box, "<strong>") != 1 {
			t.Errorf("%s: the note's word is said %d times", name, strings.Count(box, "<strong>"))
		}
		if made.LeftOut != nil && !strings.Contains(box, "mylocal") {
			t.Errorf("%s: the left-out mod is not listed", name)
		}
		if !strings.Contains(body, `id="act-favorites"`) {
			t.Errorf("%s: the link to the favorites is missing", name)
		}
	}
}

// section is body from the first occurrence of marker on, or "".
func section(body, marker string) string {
	i := strings.Index(body, marker)
	if i < 0 {
		return ""
	}
	return body[i:]
}
