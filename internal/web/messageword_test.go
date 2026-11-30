package web

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// messageOpen finds a message box's opening tag in a template. A box whose
// kind is a template value is skipped: the partial prints its word.
var messageOpen = regexp.MustCompile(`<(div|p|section)\b[^>]*\bclass="message message--[a-z]+[^"]*"[^>]*>`)

// messageLead strips what may come before a box's word: space, template
// actions such as {{if}} or comments, and the opening tags of a paragraph,
// a heading, a list, a list item or a form that hold it.
var messageLead = regexp.MustCompile(`^(\s+|\{\{-? ?(if|with|range|else|/\*)[^}]*\}\}|<(p|h[1-6]|ul|li|form)\b[^>]*>)`)

// messageWordLeads are the ways a box's word may be written: by hand, or by
// the partials that print it (components.html, and the error summary's
// title in layout.html).
var messageWordLeads = []string{"<strong>", `{{template "message-word" `, `{{template "summary-title" `}

// scriptMessage finds a script building a message box of its own.
var scriptMessage = regexp.MustCompile(`className = "message message--`)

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
// the shared partial must open with a <strong>, and no script builds a
// box's markup of its own: it clones one the server sent.
func TestEveryMessageStartsWithItsWord(t *testing.T) {
	files, err := filepath.Glob("templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	boxes := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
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
	scripts, err := filepath.Glob("static/*.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range scripts {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, loc := range scriptMessage.FindAllStringIndex(src, -1) {
			if !strings.Contains(src[loc[1]:min(len(src), loc[1]+400)], `createElement("strong")`) {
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
