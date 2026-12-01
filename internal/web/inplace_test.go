package web

import (
	"context"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"
)

// The attributes every form swapped in place carries, besides hx-post equal
// to its action (swap.js; DESIGN 6, "Toasts"): it swaps <main> with the
// <main> of the page its post lands on, and a second submit while one runs
// is dropped.
var inPlaceAttrs = map[string]string{
	"hx-select": "#main",
	"hx-target": "#main",
	"hx-swap":   "outerHTML",
	"hx-sync":   "this:drop",
}

// plainHXForms are the forms, by template and action, that post with htmx
// but are not swapped in place: each redraws one part of its page. Any other
// form with hx-post is either swapped in place or added here on purpose.
var plainHXForms = map[string]bool{
	"chat.html {{.SendPath}}":               true,
	"console.html {{.SendPath}}":            true,
	"modportal.html {{.Path}}":              true,
	"modportal.html {{$.ChangePath}}":       true,
	"modportal.html {{.ClearPath}}":         true,
	"saveplayers.html {{.PlayersReadPath}}": true,
	"server.html {{$.DismissPath}}":         true,
}

// htmlTag is one start tag: its name, its attributes, and where it ends.
type htmlTag struct {
	name  string
	attrs map[string]string
	end   int
}

var attrRe = regexp.MustCompile(`([a-zA-Z][-a-zA-Z0-9:]*)(?:="([^"]*)")?`)

// readTag reads the start tag at src[at:], which begins with "<". A
// template action between attributes, such as {{if .X}} checked{{end}}, is
// read as a space; one inside a quoted value stays part of it.
func readTag(src string, at int) htmlTag {
	var bare strings.Builder
	inQuote := false
	for i := at + 1; i < len(src); i++ {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			j := strings.Index(src[i:], "}}")
			if j < 0 {
				return htmlTag{end: len(src)}
			}
			if inQuote {
				bare.WriteString(src[i : i+j+2])
			} else {
				bare.WriteByte(' ')
			}
			i += j + 1
		case src[i] == '>' && !inQuote:
			name, rest, _ := strings.Cut(strings.TrimSpace(bare.String()), " ")
			t := htmlTag{name: strings.ToLower(name), attrs: map[string]string{}, end: i + 1}
			for _, m := range attrRe.FindAllStringSubmatch(rest, -1) {
				t.attrs[m[1]] = m[2]
			}
			return t
		default:
			if src[i] == '"' {
				inQuote = !inQuote
			}
			bare.WriteByte(src[i])
		}
	}
	return htmlTag{end: len(src)}
}

// tagsIn are the start tags of src, in order.
func tagsIn(src string) []htmlTag {
	var out []htmlTag
	for i := 0; i < len(src); {
		j := strings.IndexByte(src[i:], '<')
		if j < 0 {
			break
		}
		at := i + j
		if at+1 < len(src) && (src[at+1] == '/' || src[at+1] == '!') {
			i = at + 1
			continue
		}
		t := readTag(src, at)
		if t.name != "" {
			out = append(out, t)
		}
		i = max(t.end, at+1)
	}
	return out
}

// checkInPlace checks the forms and buttons of one template or page that
// are swapped in place against the pattern, and lists the actions of the
// forms that post with htmx but are not.
func checkInPlace(fail func(string, ...any), name, src string) (converted int, plain []string) {
	tags := tagsIn(src)
	for k := 0; k < len(tags); k++ {
		tag := tags[k]
		_, marked := tag.attrs["data-in-place"]
		if !marked {
			if _, ok := tag.attrs["hx-post"]; ok && tag.name == "form" {
				plain = append(plain, tag.attrs["action"])
			}
			continue
		}
		converted++
		switch tag.name {
		case "form":
			if a, p := tag.attrs["action"], tag.attrs["hx-post"]; a == "" || a != p {
				fail("%s: form with action %q has hx-post %q, want the same", name, a, p)
			}
		case "button":
			// A button with its own post; its form's values go with it.
			if tag.attrs["hx-post"] == "" {
				fail("%s: button %q is swapped in place but has no hx-post", name, tag.attrs["id"])
			}
			if fa, ok := tag.attrs["formaction"]; ok && fa != tag.attrs["hx-post"] {
				fail("%s: button with formaction %q has hx-post %q, want the same", name, fa, tag.attrs["hx-post"])
			}
			if tag.attrs["id"] == "" {
				fail("%s: button posting %q has no id, so focus cannot come back to it after the swap", name, tag.attrs["hx-post"])
			}
		default:
			fail("%s: data-in-place on <%s>, want a form or a button", name, tag.name)
			continue
		}
		what := tag.attrs["action"]
		if tag.name == "button" {
			what = tag.attrs["hx-post"]
		}
		for k2, want := range inPlaceAttrs {
			if got := tag.attrs[k2]; got != want {
				fail("%s: %s %q has %s=%q, want %q", name, tag.name, what, k2, got, want)
			}
		}
		for a := range tag.attrs {
			if strings.HasPrefix(a, "hx-") && a != "hx-post" && a != "hx-disinherit" && inPlaceAttrs[a] == "" {
				fail("%s: %s %q also has %s", name, tag.name, what, a)
			}
		}
		if tag.name == "button" {
			continue
		}
		isolated := tag.attrs["hx-disinherit"] == "*"
		// The form's own elements, up to its end tag.
		stop := strings.Index(src[tag.end:], "</form>")
		if stop < 0 {
			fail("%s: form %q has no end tag", name, what)
			continue
		}
		stop += tag.end
		for k+1 < len(tags) && tags[k+1].end <= stop {
			k++
			inner := tags[k]
			for a := range inner.attrs {
				if strings.HasPrefix(a, "hx-") && !isolated {
					fail("%s: <%s> inside form %q has %s; the form needs hx-disinherit=\"*\"", name, inner.name, what, a)
				}
			}
			submit := inner.name == "button" && (inner.attrs["type"] == "" || inner.attrs["type"] == "submit") || inner.name == "input" && inner.attrs["type"] == "submit"
			if submit && inner.attrs["id"] == "" {
				fail("%s: a submit button of form %q has no id, so focus cannot come back to it after the swap", name, what)
			}
		}
	}
	return converted, plain
}

// Every form swapped in place follows the one pattern, and no other form or
// control gains an hx-post unnoticed.
func TestInPlaceFormsTemplates(t *testing.T) {
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, f := range files {
		src, err := templateFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		c, plain := checkInPlace(t.Errorf, f, string(src))
		total += c
		for _, action := range plain {
			if !plainHXForms[path.Base(f)+" "+action] {
				t.Errorf("%s: form %q posts with htmx but is not swapped in place; mark it data-in-place or list it in plainHXForms", f, action)
			}
		}
	}
	if total == 0 {
		t.Error("no form is swapped in place")
	}
}

// The rendered World page: its Rename form swaps in place, posting where its
// action does.
func TestInPlaceFormsRendered(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, _ := hn.worlds.Create(context.Background(), "Base", "2.0.72", true)
	body := hn.get("/worlds/"+id, withCookie(c)).Body.String()
	if n, _ := checkInPlace(t.Errorf, "world page", body); n == 0 {
		t.Error("the World page has no form swapped in place")
	}
	if !strings.Contains(body, `id="swap-failed-toast"`) {
		t.Error("the page has no toast for an answer that did not arrive")
	}
}

// The pattern check itself: each broken form is caught.
func TestCheckInPlaceCatches(t *testing.T) {
	failed := func(src string) (int, bool) {
		var bad bool
		n, _ := checkInPlace(func(string, ...any) { bad = true }, "case", src)
		return n, bad
	}
	good := `<form method="post" action="/a" hx-post="/a" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place><button type="submit" id="a-go">Go</button></form>`
	cases := map[string]string{
		"other path":   strings.Replace(good, `hx-post="/a"`, `hx-post="/b"`, 1),
		"no select":    strings.Replace(good, ` hx-select="#main"`, "", 1),
		"no sync":      strings.Replace(good, ` hx-sync="this:drop"`, "", 1),
		"button no id": strings.Replace(good, ` id="a-go"`, "", 1),
		"inner hx":     strings.Replace(good, `<button`, `<input name="x" hx-get="/x"><button`, 1),
		"extra hx":     strings.Replace(good, `data-in-place`, `data-in-place hx-confirm="Sure?"`, 1),
		"not a form":   `<div data-in-place></div>`,
	}
	for name, src := range cases {
		if _, bad := failed(src); !bad {
			t.Errorf("%s: not caught", name)
		}
	}
	if n, bad := failed(good); n != 1 || bad {
		t.Error("a good form was refused")
	}
	isolated := strings.Replace(good, `data-in-place`, `data-in-place hx-disinherit="*"`, 1)
	isolated = strings.Replace(isolated, `<button`, `<input name="x" hx-get="/x"><button`, 1)
	if _, bad := failed(isolated); bad {
		t.Error("a form with hx-disinherit was refused its inner hx- element")
	}
	tagged := `<form action="{{.P}}" hx-post="{{.P}}" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place{{if gt .X 1}} hidden{{end}}><button id="b">x</button></form>`
	if n, bad := failed(tagged); n != 1 || bad {
		t.Error("a template action in the tag broke the check")
	}
	button := `<form method="post" action="/s"><button type="submit" id="s-pick" hx-post="/s/pick" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place>Pick</button></form>`
	if n, bad := failed(button); n != 1 || bad {
		t.Error("a good button was refused")
	}
	buttons := map[string]string{
		"button no post": strings.Replace(button, ` hx-post="/s/pick"`, "", 1),
		"button no id":   strings.Replace(button, ` id="s-pick"`, "", 1),
		"button no swap": strings.Replace(button, ` hx-swap="outerHTML"`, "", 1),
		"button extra":   strings.Replace(button, `data-in-place`, `data-in-place hx-confirm="Sure?"`, 1),
		"other action":   strings.Replace(button, `<button`, `<button formaction="/t"`, 1),
	}
	for name, src := range buttons {
		if _, bad := failed(src); !bad {
			t.Errorf("%s: not caught", name)
		}
	}
	_, plain := checkInPlace(func(string, ...any) {}, "plain", `<form action="/c" hx-post="/c" hx-target="#x"></form><select hx-post="/d"></select><form action="/e"></form>`)
	if len(plain) != 1 || plain[0] != "/c" {
		t.Errorf("plain htmx forms %q, want [/c]", plain)
	}
}
