package web

import (
	"io/fs"
	"path"
	"testing"
)

// DESIGN 7.1, "While a request runs": a button that waits on a request is
// busy in one shape, aria-busy and aria-disabled, never disabled, so it
// keeps its colours and its focus (swap.js). No template draws a busy
// button disabled, and none asks htmx to disable its buttons during a
// request (hx-disabled-elt); a form that redraws part of its page asks
// swap.js for the busy shape with data-busy instead.
func TestNoBusyButtonIsDisabled(t *testing.T) {
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("templates: %v", err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(templateFS, f)
		if err != nil {
			t.Fatal(err)
		}
		name := path.Base(f)
		for _, tag := range tagsIn(string(b)) {
			_, busy := tag.attrs["aria-busy"]
			_, disabled := tag.attrs["disabled"]
			if tag.name == "button" && busy && disabled {
				t.Errorf("%s: a busy button is disabled: %v", name, tag.attrs)
			}
			if _, ok := tag.attrs["hx-disabled-elt"]; ok {
				t.Errorf("%s: <%s> disables its buttons during a request: %v", name, tag.name, tag.attrs)
			}
		}
	}
}
