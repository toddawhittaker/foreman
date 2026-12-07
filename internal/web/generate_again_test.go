package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// stepOneTokenOf is the hidden token on a step 1 page.
func stepOneTokenOf(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`<input type="hidden" name="step_one" value="([0-9a-f]{32})">`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no step_one token on the page:\n%s", page)
	}
	return m[1]
}

// SPEC 5.6: step 1 makes the world. The same form sent again, as after
// the browser's Back, goes on to that world's step 2 instead of meeting
// the duplicate-name refusal, and never makes a second world. Sent again
// with other values it makes nothing and offers that world. A new form
// with the same name is a genuinely different world and is refused.
func TestGenerateSentAgainGoesOnWithTheSameWorld(t *testing.T) {
	hn := newGenerateHarness(t, nil)
	c := hn.signIn()
	hn.withActive("2.0.77")
	page := hn.get(PathGenerate, withCookie(c)).Body.String()
	token := stepOneTokenOf(t, page)
	count := func() int {
		list, err := hn.worlds.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	before := count()

	form := generateForm("step_one", token)
	id := idFromLocation(t, hn.postLong(PathGenerate, form, c))
	if count() != before+1 {
		t.Fatalf("worlds %d, want %d", count(), before+1)
	}

	again := hn.postLong(PathGenerate, form, c)
	if again.Code != http.StatusSeeOther || again.Header().Get("Location") != modsPath(id) {
		t.Fatalf("sent again: status %d to %q, want 303 to %s:\n%s", again.Code, again.Header().Get("Location"), modsPath(id), again.Body.String())
	}
	if count() != before+1 {
		t.Errorf("sending step 1 again made a second world")
	}

	changed := hn.postLong(PathGenerate, generateForm("step_one", token, "name", "Another name"), c)
	body := changed.Body.String()
	if changed.Code != http.StatusConflict {
		t.Fatalf("changed: status %d", changed.Code)
	}
	wantIn(t, "changed", body, `id="generate-made"`, `<a href="`+modsPath(id)+`" class="button button--primary" id="generate-made-next">Next: Mods of Fresh start</a>`,
		`<a href="`+worldPath(id)+`" id="generate-made-world">Open Fresh start</a>`,
		"Fresh start was already made from this form, so no second world was made. To change its name or game version, open its page.")
	// The note is the way on: the form keeps no button that would only
	// bring the note back, so no two controls share a name.
	if strings.Contains(body, `id="generate-button"`) {
		t.Error("the form that made its world still has its Next button")
	}
	if strings.Contains(body, "Another world already has this name") {
		t.Error("the changed form meets the name refusal")
	}
	if got := stepOneTokenOf(t, body); got != token {
		t.Errorf("the page lost its token: %s", got)
	}
	if count() != before+1 {
		t.Errorf("the changed form made a world")
	}

	// A new form, with its own token, is another world: the refusal stands.
	fresh := stepOneTokenOf(t, hn.get(PathGenerate, withCookie(c)).Body.String())
	if fresh == token {
		t.Fatal("two forms share a token")
	}
	other := hn.postLong(PathGenerate, generateForm("step_one", fresh), c)
	if other.Code == http.StatusSeeOther || !strings.Contains(other.Body.String(), "Another world already has this name") {
		t.Errorf("a new form with a taken name: status %d", other.Code)
	}
	if count() != before+1 {
		t.Errorf("a new form with a taken name made a world")
	}
}

// SPEC 5.6: once the world the form made has left the flow (here it is
// deleted), the form makes a world again as usual.
func TestGenerateSentAgainAfterTheWorldIsGone(t *testing.T) {
	hn := newGenerateHarness(t, nil)
	c := hn.signIn()
	hn.withActive("2.0.77")
	token := stepOneTokenOf(t, hn.get(PathGenerate, withCookie(c)).Body.String())
	form := generateForm("step_one", token)
	id := idFromLocation(t, hn.postLong(PathGenerate, form, c))
	if err := hn.worlds.Delete(context.Background(), id, "Fresh start", "admin"); err != nil {
		t.Fatal(err)
	}
	if again := idFromLocation(t, hn.postLong(PathGenerate, form, c)); again == id {
		t.Errorf("the gone world %s came back", id)
	}
}

// SPEC 5.6: a step 1 form is remembered for stepOneKeep by the server's
// clock. Sent again after that, it is a new form, and the name it made is
// taken.
func TestGenerateSentAgainAfterTheFormExpired(t *testing.T) {
	hn := newGenerateHarness(t, nil)
	c := hn.signIn()
	hn.withActive("2.0.77")
	token := stepOneTokenOf(t, hn.get(PathGenerate, withCookie(c)).Body.String())
	form := generateForm("step_one", token)
	id := idFromLocation(t, hn.postLong(PathGenerate, form, c))
	hn.clock.Advance(stepOneKeep - time.Minute)
	if again := hn.postLong(PathGenerate, form, c); again.Header().Get("Location") != modsPath(id) {
		t.Fatalf("within %v: status %d to %q, want the world's step 2", stepOneKeep, again.Code, again.Header().Get("Location"))
	}
	hn.clock.Advance(2 * time.Minute)
	late := hn.postLong(PathGenerate, form, c)
	if late.Code == http.StatusSeeOther || !strings.Contains(late.Body.String(), "Another world already has this name") {
		t.Errorf("after %v: status %d to %q, want the name refusal", stepOneKeep, late.Code, late.Header().Get("Location"))
	}
}

// A token is kept only when it is one Foreman could have made.
func TestStepOneToken(t *testing.T) {
	good := newStepOneToken()
	if stepOneToken(good) != good {
		t.Error("a good token was replaced")
	}
	for _, bad := range []string{"", "xyz", strings.Repeat("a", 31), strings.Repeat("g", 32)} {
		if got := stepOneToken(bad); got == bad || len(got) != 32 {
			t.Errorf("%q kept as %q", bad, got)
		}
	}
}

// SPEC 5.6, 5.12, 9.13: a form started from a favorite with mods, sent
// again with the same values, goes on as the first send did, to the review
// of the favorite's mods, so Back then Next never loses them.
func TestGenerateSentAgainFromAFavoriteGoesOnToItsMods(t *testing.T) {
	hn, favs := newFavoritesHarness(t)
	c := hn.signIn()
	hn.withActive("2.0.77")
	favID, err := favs.Make(context.Background(), favSource(t, hn), "Club start")
	if err != nil {
		t.Fatal(err)
	}
	token := stepOneTokenOf(t, hn.get(PathGenerate, withCookie(c)).Body.String())
	form := generateForm("name", "From fav", "favorite", favID, "step_one", token)
	first := hn.postLong(PathGenerate, form, c)
	if first.Code != http.StatusSeeOther {
		t.Fatalf("first send: status %d:\n%s", first.Code, first.Body.String())
	}
	id := strings.TrimSuffix(strings.TrimPrefix(strings.SplitN(first.Header().Get("Location"), "?", 2)[0], PathWorlds+"/"), "/mods/plan")
	again := hn.postLong(PathGenerate, form, c)
	// The review opens from a draft of the picks, without the "made" note.
	want := worldURL(PathModPlan, id) + "?" + draftField + "="
	if loc := again.Header().Get("Location"); again.Code != http.StatusSeeOther || !strings.HasPrefix(loc, want) || strings.Contains(loc, generatedQuery) {
		t.Errorf("sent again: status %d to %q, want 303 to %s…", again.Code, loc, want)
	}
}
