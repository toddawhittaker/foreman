package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 11.2, 17: a raw edit refused for lines hands the page those lines in
// the order of the summary links, so a script can put the caret on the named
// one; the field is described by the summary heading, not the whole summary.
func TestSettingsRawEditorNamesTheLinesForTheCaret(t *testing.T) {
	r := newSettingsRig(t)
	path := r.path("/raw/server-settings.json")

	form := r.getAs(r.cookie, path).Body.String()
	if !strings.Contains(form, "settingsraw.js") {
		t.Errorf("the raw editor does not load its script:\n%s", form)
	}
	if strings.Contains(form, "data-error-lines") {
		t.Error("an editor with no error names lines")
	}
	if strings.Contains(r.getAs(r.cookie, r.path("")).Body.String(), "settingsraw.js") {
		t.Error("the form page loads the raw editor's script")
	}

	bad := "{\n  \"name\": \"x\",\n  \"max_players\": \"ten\",\n  \"auto_pause\": 3,\n  \"description\": \"\",\n  \"visibility\": {\"public\": false, \"lan\": true}\n}\n"
	body := r.postAs(r.cookie, path, url.Values{"content": {bad}}).Body.String()
	for _, want := range []string{`data-error-lines="3,4"`, `aria-describedby="content-hint content-secrets error-summary-heading"`} {
		if !strings.Contains(body, want) {
			t.Errorf("refused editor lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `content-secrets error-summary"`) {
		t.Error("the field is described by the whole summary")
	}

	// A missing key has no line of its own.
	body = r.postAs(r.cookie, path, url.Values{"content": {"{\n  \"name\": \"x\"\n}\n"}}).Body.String()
	if !strings.Contains(body, `data-error-lines="0`) {
		t.Errorf("a missing key was given a line:\n%s", body)
	}
}

// SPEC 11.2, 11.4, 14.8: a refused raw edit shows its text again without
// the secrets typed into it, quotes no line that held one, and still names
// the right lines; postAs fails on any secret in the answer.
func TestSettingsRawRefusalShowsNoTypedSecret(t *testing.T) {
	r := newSettingsRig(t)
	path := r.path("/raw/server-settings.json")

	sameLine := "{\n  \"name\": \"x\",\n  \"game_password\": \"newpass-typed\", \"max_players\": \"ten\",\n" +
		"  \"token\": \"newpass-typed\",\n  \"auto_pause\": 3,\n  \"description\": \"\",\n" +
		"  \"visibility\": {\"public\": false, \"lan\": true}\n}\n"
	body := r.postAs(r.cookie, path, url.Values{"content": {sameLine}}).Body.String()
	for _, want := range []string{`data-error-lines="3,5"`, "max_players", "auto_pause", `id="raw-secrets-removed"`} {
		if !strings.Contains(body, want) {
			t.Errorf("refused editor lacks %q:\n%s", want, body)
		}
	}
	// With no secret typed, nothing was taken out and the page says nothing of it.
	plain := "{\n  \"name\": \"x\",\n  \"max_players\": \"ten\"\n}\n"
	body = r.postAs(r.cookie, path, url.Values{"content": {plain}}).Body.String()
	if strings.Contains(body, `id="raw-secrets-removed"`) {
		t.Errorf("a refusal with no secret typed says one was taken out:\n%s", body)
	}

	// Text that is not JSON and names no secret key is shown again as
	// typed, so a syntax error does not throw the edit away.
	typo := "{\n  \"name\": \"typed-name\",\n  \"max_players\": 1 \"auto_pause\": true\n}\n"
	rec := r.postAs(r.cookie, path, url.Values{"content": {typo}})
	body = rec.Body.String()
	if rec.Code != 400 || !strings.Contains(body, "typed-name") || !strings.Contains(body, `data-error-lines="3"`) {
		t.Errorf("syntax error without a secret: %d\n%s", rec.Code, body)
	}

	// Text that is not JSON and names a secret key cannot be cleaned, so
	// the editor goes back to the saved file and the error names the line
	// without quoting it.
	malformed := "{\n  \"name\": \"x\",\n  \"game_password\": \"newpass-typed\" \"max_players\": 1\n}\n"
	rec = r.postAs(r.cookie, path, url.Values{"content": {malformed}})
	body = rec.Body.String()
	if rec.Code != 400 || !strings.Contains(body, "Family base") || strings.Contains(body, `data-error-lines="3"`) {
		t.Errorf("malformed refusal: %d\n%s", rec.Code, body)
	}
}

// SPEC 11.2, 11.3: a raw edit that turns a key "a.b" into a key "b" inside
// "a" is a change to confirm, though both have the same dotted name.
func TestSettingsRawDottedKeyToObjectIsAChange(t *testing.T) {
	r := newSettingsRig(t)
	path := r.path("/raw/server-settings.json")
	const head = "{\n  \"name\": \"x\",\n  \"description\": \"\",\n  \"max_players\": 0,\n" +
		"  \"visibility\": {\"public\": false, \"lan\": true},\n"
	r.write(world.ServerSettingsFile, head+"  \"mod.option\": 1\n}\n")
	edit := head + "  \"mod\": {\"option\": 1}\n}\n"
	body := r.postAs(r.cookie, path, url.Values{"content": {edit}}).Body.String()
	if !strings.Contains(body, `name="token"`) || !strings.Contains(body, "mod.option") {
		t.Errorf("the edit was not staged for confirmation:\n%s", body)
	}
}
