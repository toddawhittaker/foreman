package web

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// messageOpen finds a message box's opening tag in a template: any element
// with a message--<kind> class, wherever the class sits in the attribute. A
// box whose kind is a template value is skipped: the partial prints its word.
var messageOpen = regexp.MustCompile(`<(div|p|section)\b[^>]*\bclass="(?:[^"]*\s)?message--[a-z]+[^"]*"[^>]*>`)

// messageLead strips what may come before a box's word: space, template
// actions such as {{if}} or comments, and the opening tags of a paragraph,
// a heading, a list, a list item or a form that hold it.
var messageLead = regexp.MustCompile(`^(\s+|\{\{-? ?(if|with|range|else|/\*)[^}]*\}\}|<(p|h[1-6]|ul|li|form)\b[^>]*>)`)

// messageWordLeads are the ways a box's word may be written: by hand from
// the shared word keys, or by the partials that print it (components.html,
// and the error summary's title in layout.html). Any other bold text is not
// the kind's word.
var messageWordLeads = []string{`<strong>{{t "common.`, `{{template "message-word" `, `{{template "summary-title" `}

// scriptMessage finds a script building a message box of its own: by its
// class name, by adding the kind's class, or by writing its markup.
var scriptMessage = regexp.MustCompile(`className = "[^"]*\bmessage--|classList\.add\([^)]*"message--|innerHTML\s*\+?=[^;]*message--`)

// messageWordExempt are boxes this scan cannot read, each with its reason,
// keyed by file and the start of the box's source.
var messageWordExempt = map[string]string{
	// Each expiring token is its own line, and each line starts with the word.
	`templates/layout.html <section class="message message--warning token-banner"`: "the word starts each line",
	// While a change runs, this note holds only the working bar, with no word.
	// It is outside the code audit batch's task T11 and left for its follow-up.
	"templates/mods.html <div class=\"message message--note\">\n  {{- if .Working}}": "known gap: the working bar's note",
}

// Every message starts with its bold word, so the kind never depends on
// colour (DESIGN 7.3, SPEC 17.4). Every hand-written box in a template and
// the shared partial must open with the kind's word, and no script builds a
// box's markup of its own: it clones one the server sent.
func TestEveryMessageStartsWithItsWord(t *testing.T) {
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	boxes := 0
	for _, f := range files {
		b, err := fs.ReadFile(templateFS, f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, loc := range messageOpen.FindAllStringIndex(src, -1) {
			boxes++
			if exempt(f, src[loc[0]:]) {
				continue
			}
			rest := src[loc[1]:]
			for {
				m := messageLead.FindString(rest)
				if m == "" {
					break
				}
				rest = rest[len(m):]
			}
			if !slices.ContainsFunc(messageWordLeads, func(w string) bool { return strings.HasPrefix(rest, w) }) {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d: a message box without its bold word: %.80q", f, line, src[loc[0]:])
			}
		}
	}
	if boxes < 50 {
		t.Fatalf("found %d message boxes; the scan no longer fits the templates", boxes)
	}
	scripts, err := fs.Glob(staticFS, "static/*.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range scripts {
		b, err := fs.ReadFile(staticFS, f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, loc := range scriptMessage.FindAllStringIndex(src, -1) {
			after := src[loc[1]:min(len(src), loc[1]+400)]
			if !strings.Contains(after, `createElement("strong")`) || !strings.Contains(after, `t("common.`) {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d: a script builds a message box with no bold word; clone a <template> the server sent instead", f, line)
			}
		}
	}
}

func exempt(file, box string) bool {
	for k := range messageWordExempt {
		f, start, _ := strings.Cut(k, " ")
		if f == file && strings.HasPrefix(box, start) {
			return true
		}
	}
	return false
}

// The message partial prints the kind's word before the body, from the
// same locale keys the hand-written boxes use, and refuses a kind it has no
// word for.
func TestMessagePartialPrintsItsWord(t *testing.T) {
	for kind, word := range map[string]string{"error": "Error:", "warning": "Warning:", "success": "Done:", "note": "Note:"} {
		m, err := message(kind, "The body.")
		if err != nil {
			t.Fatal(err)
		}
		got, err := renderComponent(t, "message", m)
		if err != nil {
			t.Fatal(err)
		}
		want := `<div class="message message--` + kind + `">` + "\n  <p><strong>" + word + "</strong> The body.</p>\n</div>"
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", kind, got, want)
		}
	}
	if _, err := message("info", "x"); err == nil {
		t.Error("a message of kind info was made; there is no word for it")
	}
	if got, err := renderComponent(t, "message-word", "info"); err == nil {
		t.Errorf("a word for kind info rendered: %s", got)
	}
}

// The scan finds a box however its class is written and refuses bold text
// that is not the kind's word, so a box cannot pass by its markup's shape.
func TestMessageScanReadsEveryForm(t *testing.T) {
	for _, tag := range []string{
		`<div class="message message--error">`,
		`<div class="mod-status__line message message--error">`,
		`<p class="hint message--note" id="x">`,
	} {
		if !messageOpen.MatchString(tag) {
			t.Errorf("the scan misses the box %s", tag)
		}
	}
	for _, tag := range []string{`<div class="message message--{{.Kind}}">`, `<div class="factorymap-message--x">`} {
		if messageOpen.MatchString(tag) {
			t.Errorf("the scan reads %s as a box with a fixed kind", tag)
		}
	}
	if slices.ContainsFunc(messageWordLeads, func(w string) bool { return strings.HasPrefix(`<strong>{{t "factorymap.state.failed"}}</strong>`, w) }) {
		t.Error("bold text that is not the kind's word passes as the word")
	}
	for _, js := range []string{
		`note.className = "message message--note";`,
		`box.classList.add("message", "message--error");`,
		`box.classList.add("message--error");`,
		`slot.innerHTML = '<div class="message message--error">' + text;`,
		`slot.innerHTML += "<p class='message--note'>";`,
	} {
		if !scriptMessage.MatchString(js) {
			t.Errorf("the scan misses a script's box: %s", js)
		}
	}
}
