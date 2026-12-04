package gamesettings

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

const fullFile = `{
  "name": "My game",
  "game_password": "hunter2",
  "tags": [ "a", "b" ],
  "username": "todd",
  "password": "",
  "visibility": { "public": false, "lan": true },
  "token": "tok-123",
  "extra_unknown": { "x": 1 }
}
`

func TestStripSecrets(t *testing.T) {
	got, set := StripSecrets([]byte(fullFile))
	want := `{
  "name": "My game",
  "tags": [ "a", "b" ],
  "visibility": { "public": false, "lan": true },
  "extra_unknown": { "x": 1 }
}
`
	if string(got) != want {
		t.Errorf("stripped:\n%s\nwant:\n%s", got, want)
	}
	for _, s := range []string{"hunter2", "todd", "tok-123", "game_password", "username", "token"} {
		if strings.Contains(string(got), s) {
			t.Errorf("stripped text still holds %q", s)
		}
	}
	wantSet := map[string]bool{"game_password": true, "username": true, "token": true}
	if !reflect.DeepEqual(set, wantSet) {
		t.Errorf("set = %v", set)
	}
}

func TestStripSecretsLayouts(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"only secrets", `{"token":"a"}`, `{}`},
		{"compact", `{"name":"x","token":"a","tags":[]}`, `{"name":"x","tags":[]}`},
		{"secret first", "{\n  \"token\": \"a\",\n  \"name\": \"x\"\n}", "{\n  \"name\": \"x\"\n}"},
		{"secret last", "{\n  \"name\": \"x\",\n  \"token\": \"a\"\n}", "{\n  \"name\": \"x\"\n}"},
		{"adjacent", `{"password":"a","token":"b","name":"x"}`, `{"name":"x"}`},
		{"secret with object value", `{"token":{"s":"hunter2"},"name":"x"}`, `{"name":"x"}`},
		{"none", "{\"name\": \"x\"}\n", "{\"name\": \"x\"}\n"},
		{"repeated key", `{"token":"a","name":"x","token":"b"}`, `{"name":"x"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := StripSecrets([]byte(tc.in))
			if string(got) != tc.want {
				t.Errorf("got %q want %q", got, tc.want)
			}
			if !json.Valid(got) {
				t.Errorf("result is not JSON: %q", got)
			}
		})
	}
}

func TestStripSecretsRefusesWhatItCannotParse(t *testing.T) {
	for _, in := range []string{``, `{"game_password": "hunter2"`, `[1]`, `{"game_password": "hunter2",}`} {
		got, set := StripSecrets([]byte(in))
		if got != nil || len(set) != 0 || set == nil {
			t.Errorf("%q: got %q, %v", in, got, set)
		}
	}
	big := []byte(`{"game_password":"x"}` + strings.Repeat(" ", MaxBytes))
	if got, _ := StripSecrets(big); got != nil {
		t.Error("oversize input was returned")
	}
}

// Saving what the editor showed keeps every secret (SPEC 11.4).
func TestSecretsRoundTrip(t *testing.T) {
	stripped, _ := StripSecrets([]byte(fullFile))
	merged := MergeSecrets(stripped, []byte(fullFile))
	if !json.Valid(merged) {
		t.Fatalf("not JSON: %s", merged)
	}
	if got := Diff([]byte(fullFile), merged); len(got) != 0 {
		t.Errorf("round trip changed the file: %+v\n%s", got, merged)
	}
	// The password key was an empty string, which is "not set", so it is not restored.
	var m map[string]any
	if err := json.Unmarshal(merged, &m); err != nil {
		t.Fatal(err)
	}
	if m["game_password"] != "hunter2" || m["username"] != "todd" || m["token"] != "tok-123" {
		t.Errorf("secrets lost: %v", m)
	}
	// Order of what was kept is the editor's order.
	if strings.Index(string(merged), `"name"`) > strings.Index(string(merged), `"visibility"`) {
		t.Errorf("order changed:\n%s", merged)
	}
}

func TestMergeSecrets(t *testing.T) {
	current := `{"name": "a", "game_password": "old", "token": "t"}`
	tests := []struct {
		name, edited, want string
	}{
		{"restores at the end", `{"name": "b"}`, `{"name": "b","game_password": "old","token": "t"}`},
		{"restores into an empty object", `{}`, "{\n  \"game_password\": \"old\",\n  \"token\": \"t\"\n}"},
		{"keeps layout", "{\n  \"name\": \"b\"\n}\n", "{\n  \"name\": \"b\",\n  \"game_password\": \"old\",\n  \"token\": \"t\"\n}\n"},
		{"edited value wins", `{"game_password": "new"}`, `{"game_password": "new","token": "t"}`},
		{"empty string clears", `{"game_password": "", "token": null}`, `{"game_password": "", "token": null}`},
		{"nothing to restore", `{"game_password": "x", "token": "y"}`, `{"game_password": "x", "token": "y"}`},
		{"invalid edit is returned as is", `{"name": `, `{"name": `},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := string(MergeSecrets([]byte(tc.edited), []byte(current)))
			if got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestMergeSecretsBadCurrent(t *testing.T) {
	for _, cur := range []string{``, `{"game_password": `, `[]`} {
		if got := MergeSecrets([]byte(`{"a": 1}`), []byte(cur)); string(got) != `{"a": 1}` {
			t.Errorf("current %q: got %q", cur, got)
		}
	}
}

// A secret with an awkward value is carried across byte for byte (compacted).
func TestMergeSecretsKeepsOddValues(t *testing.T) {
	current := `{"game_password": "quote\" and \\ and é"}`
	got := MergeSecrets([]byte(`{}`), []byte(current))
	var m map[string]string
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if m["game_password"] != "quote\" and \\ and é" {
		t.Errorf("got %q", m["game_password"])
	}
}

func TestStripSecretsOnExampleFile(t *testing.T) {
	b, err := os.ReadFile("testdata/2.1-server-settings.example.json")
	if err != nil {
		t.Fatal(err)
	}
	stripped, set := StripSecrets(b)
	if len(set) != 0 {
		t.Errorf("example holds empty secrets, set = %v", set)
	}
	if errs := Validate(FileServerSettings, Line21, stripped); len(errs) != 0 {
		t.Errorf("stripped example no longer validates: %+v", errs)
	}
	if !strings.Contains(string(stripped), "_comment_credentials") {
		t.Error("comment keys were lost")
	}
}

// SPEC 11.2, 11.4: text echoed back to the raw editor keeps no secret key,
// stays one JSON object, and keeps every other line where it was, so an
// error's line number still names the right line.
func TestStripSecretsKeepLines(t *testing.T) {
	tests := []string{
		"{\n  \"name\": \"x\",\n  \"game_password\": \"pw\",\n  \"max_players\": 1\n}\n",
		"{\"game_password\": \"pw\", \"max_players\": \"ten\",\n  \"token\":\n    \"tk\"\n}",
		"{\n  \"name\": \"x\"\n  , \"password\": \"pw\"\n  , \"username\": \"u\"\n}",
		"{\"token\": \"tk\"}",
		"{\n  \"password\": \"a\",\n  \"password\": \"b\"\n}\n",
		"{}",
	}
	for _, in := range tests {
		out, removed := StripSecretsKeepLines([]byte(in))
		if out == nil {
			t.Fatalf("%q: nil", in)
		}
		if removed != (in != "{}") {
			t.Errorf("%q: removed %v", in, removed)
		}
		for _, s := range []string{"pw", "tk", `"u"`, `"a"`, `"b"`, "password", "token", "username"} {
			if strings.Contains(string(out), s) {
				t.Errorf("%q kept %q: %q", in, s, out)
			}
		}
		if strings.Count(string(out), "\n") != strings.Count(in, "\n") {
			t.Errorf("%q changed its line count: %q", in, out)
		}
		var v map[string]any
		if err := json.Unmarshal(out, &v); err != nil {
			t.Errorf("%q gave invalid JSON %q: %v", in, out, err)
		}
		inLines, outLines := strings.Split(in, "\n"), strings.Split(string(out), "\n")
		for i, l := range inLines {
			if strings.Contains(l, "max_players") && !strings.Contains(outLines[i], "max_players") {
				t.Errorf("%q moved line %d: %q", in, i+1, out)
			}
		}
	}
	if out, _ := StripSecretsKeepLines([]byte(`{"password": "pw",`)); out != nil {
		t.Error("malformed text was returned")
	}
	if out, removed := StripSecretsKeepLines([]byte("{\n  \"name\": \"x\" , \"max_players\": 1\n}")); out == nil || removed {
		t.Errorf("text with no secret: %q, removed %v", out, removed)
	}
}

// SPEC 11.4, 14.8: text that is not JSON is shown again only when it cannot
// hold a secret: no secret key in quotes and no \u escape that could spell one.
func TestMayNameSecret(t *testing.T) {
	for _, k := range SecretKeys {
		if !MayNameSecret([]byte(`{"name": "x", "` + k + `": "pw",`)) {
			t.Errorf("%s: not found", k)
		}
	}
	if !MayNameSecret([]byte(`{"pass\u0077ord": "pw",`)) {
		t.Error("an escaped key was not found")
	}
	// Text that is not JSON need not quote a key the usual way: a broken
	// quote, single quotes, no quotes or another case still name one.
	for _, in := range []string{
		`{"game_password:"hunter2"}`,
		`{'token': 'abc'}`,
		`game_password: "x"`,
		`{"Game_Password": "x",`,
	} {
		if !MayNameSecret([]byte(in)) {
			t.Errorf("%s: not found", in)
		}
	}
	if MayNameSecret([]byte("{\n  \"name\": \"x\"\n  \"max_players\": 1\n}")) {
		t.Error("text with no secret key was held back")
	}
}
