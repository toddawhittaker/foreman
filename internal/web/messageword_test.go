package web

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// messageOpen finds a message box written by hand in a template: any
// element with a message--<kind> class, wherever the class sits in the
// attribute. A box whose kind is a template value is skipped: only the
// partial writes one.
var messageOpen = regexp.MustCompile(`<(div|p|section)\b[^>]*\bclass="(?:[^"]*\s)?message--[a-z]+[^"]*"[^>]*>`)

// partialOpen finds a box opened by the message-open partial with no body,
// which writes its own lead; group 1 is the kind when it is a literal.
var partialOpen = regexp.MustCompile(`\{\{template "message-open" \(message (?:"([a-z]+)"|\$?[.\w]+) nil\b[^}]*\}\}`)

// partialCall finds every use of the message partials.
var partialCall = regexp.MustCompile(`\{\{template "message(?:-open)?" \(message `)

// messageLead strips what may come before a box's word: space, template
// actions such as {{if}} or comments, and the opening tags of a paragraph,
// a heading, a list, a list item or a form that hold it.
var messageLead = regexp.MustCompile(`^(\s+|\{\{-? ?(if|with|range|else|/\*)[^}]*\}\}|<(p|h[1-6]|ul|li|form)\b[^>]*>)`)

// messageWordLeads are the ways a box that writes its own lead may start
// it: the message-word partial, or the error summary's title in
// layout.html, which prints the same word. Any other bold text is not the
// kind's word.
var messageWordLeads = []string{`{{template "message-word" `, `{{template "summary-title" `}

// scriptMessage finds a script building a message box of its own: by its
// class name, by adding the kind's class, or by writing its markup.
var scriptMessage = regexp.MustCompile(`className = "[^"]*\bmessage--|classList\.add\([^)]*"message--|innerHTML\s*\+?=[^;]*message--`)

// messageKeptByHand are the boxes still written by hand, each with its
// reason, keyed by file and the start of the box's source.
var messageKeptByHand = map[string]string{
	// A landmark with its own heading, and each expiring token is its own
	// line that starts with the word: not a box with one lead.
	`templates/layout.html <section class="message message--warning token-banner"`: "the word starts each line",
}

// Every message box goes through the message partials (DESIGN 7.3), so
// each looks and reads the same: no template writes a box by hand, and no
// script builds one's markup of its own; it clones one the server sent.
func TestEveryMessageGoesThroughThePartial(t *testing.T) {
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	calls := 0
	for _, f := range files {
		b, err := fs.ReadFile(templateFS, f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		calls += len(partialCall.FindAllStringIndex(src, -1))
		if f == "templates/components.html" {
			continue
		}
		for _, loc := range messageOpen.FindAllStringIndex(src, -1) {
			if handWritten(f, src[loc[0]:]) {
				continue
			}
			line := strings.Count(src[:loc[0]], "\n") + 1
			t.Errorf("%s:%d: a message box written by hand; use the message partial (components.html): %.80q", f, line, src[loc[0]:])
		}
	}
	if calls < 100 {
		t.Fatalf("found %d uses of the message partials; the scan no longer fits the templates", calls)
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

// Every message starts with its bold word, so the kind never depends on
// colour (DESIGN 7.3, SPEC 17.4). The partial prints it before a body; a
// box opened with no body must start its own lead with the message-word
// partial, of the box's own kind.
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
		for _, m := range partialOpen.FindAllStringSubmatchIndex(src, -1) {
			boxes++
			line := strings.Count(src[:m[0]], "\n") + 1
			rest := src[m[1]:]
			for {
				l := messageLead.FindString(rest)
				if l == "" {
					break
				}
				rest = rest[len(l):]
			}
			if !slices.ContainsFunc(messageWordLeads, func(w string) bool { return strings.HasPrefix(rest, w) }) {
				t.Errorf("%s:%d: a message box without its bold word: %.80q", f, line, src[m[0]:])
				continue
			}
			if m[2] >= 0 {
				kind := src[m[2]:m[3]]
				if strings.HasPrefix(rest, `{{template "message-word" `) && !strings.HasPrefix(rest, `{{template "message-word" "`+kind+`"`) {
					t.Errorf("%s:%d: a %s box whose word is another kind's: %.60q", f, line, kind, rest)
				}
			}
		}
	}
	if boxes < 10 {
		t.Fatalf("found %d boxes that write their own lead; the scan no longer fits the templates", boxes)
	}
}

func handWritten(file, box string) bool {
	for k := range messageKeptByHand {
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
	for _, call := range []string{
		`{{template "message-open" (message "note" nil)}}`,
		`{{template "message-open" (message .Kind nil)}}`,
		`{{template "message-open" (message $kind nil "id" "x")}}`,
	} {
		if !partialOpen.MatchString(call) {
			t.Errorf("the scan misses a box that writes its own lead: %s", call)
		}
	}
	if partialOpen.MatchString(`{{template "message-open" (message "note" (t "x") "id" "nil")}}`) {
		t.Error("the scan reads a box with a body as one that writes its own lead")
	}
	if slices.ContainsFunc(messageWordLeads, func(w string) bool { return strings.HasPrefix(`<strong>{{t "common.label.note"}}</strong>`, w) }) {
		t.Error("bold text written by hand passes as the word; only the message-word partial prints it")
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

// The partial writes the box's own attributes after its kind's classes:
// an id, more classes, a focus target, a role, a script's keys, and hidden;
// a condition is read as {{if}} reads it. message-open leaves the box open
// for what follows the lead, and with no body writes no lead.
func TestMessagePartialAttributes(t *testing.T) {
	m, err := message("error", "Failed.", "id", "x-error", "class", "wide", "focus", true, "autofocus", "yes", "role", "alert", "flip", "row", "hook", "slot", "hidden", 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := renderComponent(t, "message", m)
	if err != nil {
		t.Fatal(err)
	}
	want := `<div class="message message--error wide" id="x-error" tabindex="-1" autofocus role="alert" data-flip="row" data-hook="slot">` + "\n  <p><strong>Error:</strong> Failed.</p>\n</div>"
	if got != want {
		t.Errorf("message:\n got %s\nwant %s", got, want)
	}
	open, err := message("note", nil, "hidden", true)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := renderComponent(t, "message-open", open); err != nil || got != `<div class="message message--note" hidden>` {
		t.Errorf("message-open with no body: got %q, %v", got, err)
	}
	if got, err := renderComponent(t, "message-close", nil); err != nil || got != `</div>` {
		t.Errorf("message-close: got %q, %v", got, err)
	}
	for _, bad := range [][]any{{"id"}, {"title", "x"}, {"id", 3}, {"autofocus", true}} {
		if _, err := message("note", "x", bad...); err == nil {
			t.Errorf("message with %v was made", bad)
		}
	}
}
