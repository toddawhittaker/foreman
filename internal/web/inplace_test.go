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

// plainHXControls are the other elements, by template and hx-post, that
// post with htmx but are not swapped in place: each redraws one part of its
// page as its value changes, or reads its form as the page loads, by a post
// since the read can start a game run (SPEC 14.7). Any other element with
// hx-post is either a marked button or added here on purpose.
var plainHXControls = map[string]bool{
	"modplan.html {{.RedrawPath}}":       true,
	"modplan.html {{$.Page.RedrawPath}}": true,
	"modplan.html {{$p.RedrawPath}}":     true,
	"modplan.html {{$r.Path}}":           true,
	"newmap.html {{.PreviewPath}}":       true,
	"newmap.html {{.RefreshPath}}":       true,
	"newmap.html {{.ReadPath}}":          true,
	"modsettingsform.html {{.FormPath}}": true,
}

// htmlTag is one start tag: its name, its attributes, and where it starts
// and ends.
type htmlTag struct {
	name  string
	attrs map[string]string
	start int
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
			t := htmlTag{name: strings.ToLower(name), attrs: map[string]string{}, start: at, end: i + 1}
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

// formOf is the form the button at tags[k] submits: the one its form
// attribute names, or else the form it sits in. ok is false when there is
// none.
func formOf(tags []htmlTag, k int, src string) (form htmlTag, ok bool) {
	if id, named := tags[k].attrs["form"]; named {
		for _, t := range tags {
			if t.name == "form" && t.attrs["id"] == id {
				return t, true
			}
		}
		return htmlTag{}, false
	}
	for j := k - 1; j >= 0; j-- {
		if tags[j].name != "form" {
			continue
		}
		if strings.Contains(src[tags[j].end:tags[k].start], "</form>") {
			return htmlTag{}, false
		}
		return tags[j], true
	}
	return htmlTag{}, false
}

// checkInPlace checks the forms and buttons of one template or page that
// are swapped in place against the pattern, and lists the actions of the
// forms, and the hx-post of the other elements, that post with htmx but are
// not.
func checkInPlace(fail func(string, ...any), name, src string) (converted int, plainForms, plainControls []string) {
	tags := tagsIn(src)
	for k := 0; k < len(tags); k++ {
		tag := tags[k]
		_, marked := tag.attrs["data-in-place"]
		if !marked {
			if p, ok := tag.attrs["hx-post"]; ok {
				if tag.name == "form" {
					plainForms = append(plainForms, tag.attrs["action"])
				} else {
					plainControls = append(plainControls, p)
				}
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
			// Without script the button posts where its formaction, or else
			// its form's action, says, so htmx posts there too.
			if form, ok := formOf(tags, k, src); !ok {
				fail("%s: button %q is swapped in place but has no form, so it posts nothing without script", name, tag.attrs["id"])
			} else if fa, ok := tag.attrs["formaction"]; ok && fa != tag.attrs["hx-post"] {
				fail("%s: button with formaction %q has hx-post %q, want the same", name, fa, tag.attrs["hx-post"])
			} else if !ok && form.attrs["action"] != tag.attrs["hx-post"] {
				fail("%s: button %q in a form with action %q has hx-post %q and no formaction, want the same", name, tag.attrs["id"], form.attrs["action"], tag.attrs["hx-post"])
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
	return converted, plainForms, plainControls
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
		c, plainForms, plainControls := checkInPlace(t.Errorf, f, string(src))
		total += c
		for _, action := range plainForms {
			if !plainHXForms[path.Base(f)+" "+action] {
				t.Errorf("%s: form %q posts with htmx but is not swapped in place; mark it data-in-place or list it in plainHXForms", f, action)
			}
		}
		for _, post := range plainControls {
			if !plainHXControls[path.Base(f)+" "+post] {
				t.Errorf("%s: an element with hx-post %q is not swapped in place; mark its button data-in-place or list it in plainHXControls", f, post)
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
	if n, _, _ := checkInPlace(t.Errorf, "world page", body); n == 0 {
		t.Error("the World page has no form swapped in place")
	}
	if !strings.Contains(body, `id="swap-failed-toast"`) {
		t.Error("the page has no toast for an answer that did not arrive")
	}
	if !strings.Contains(body, `id="swap-busy-toast"`) || !strings.Contains(body, `data-toast-key="swap-busy"`) {
		t.Error("the page has no toast for a press not sent while another post runs")
	}
	if !strings.Contains(body, `id="swap-waited-toast"`) || !strings.Contains(body, `data-toast-key="swap-waited"`) || !strings.Contains(body, "Your change may still be running.") {
		t.Error("the page has no toast of its own for a plain post's wait that ended unanswered")
	}
}

// The pattern check itself: each broken form is caught.
func TestCheckInPlaceCatches(t *testing.T) {
	failed := func(src string) (int, bool) {
		var bad bool
		n, _, _ := checkInPlace(func(string, ...any) { bad = true }, "case", src)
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
	button := `<form method="post" action="/s"><button type="submit" id="s-pick" formaction="/s/pick" hx-post="/s/pick" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place>Pick</button></form>`
	if n, bad := failed(button); n != 1 || bad {
		t.Error("a good button was refused")
	}
	// No formaction: it posts where its form does, the form named by form=
	// included.
	own := strings.Replace(strings.Replace(button, ` formaction="/s/pick"`, "", 1), `action="/s"`, `action="/s/pick"`, 1)
	named := `<form id="f" method="post" action="/s/pick"></form><p>` + strings.Replace(strings.Replace(button, ` formaction="/s/pick"`, ` form="f"`, 1), `<form method="post" action="/s">`, "", 1)
	for what, src := range map[string]string{"in its form": own, "named by form=": named} {
		if n, bad := failed(src); n != 1 || bad {
			t.Errorf("a good button posting %s was refused", what)
		}
	}
	buttons := map[string]string{
		"button no post": strings.Replace(button, ` hx-post="/s/pick"`, "", 1),
		"button no id":   strings.Replace(button, ` id="s-pick"`, "", 1),
		"button no swap": strings.Replace(button, ` hx-swap="outerHTML"`, "", 1),
		"button extra":   strings.Replace(button, `data-in-place`, `data-in-place hx-confirm="Sure?"`, 1),
		"other action":   strings.Replace(button, ` formaction="/s/pick"`, ` formaction="/t"`, 1),
		"form's action":  strings.Replace(button, ` formaction="/s/pick"`, "", 1),
		"no form":        strings.Replace(strings.Replace(button, `<form method="post" action="/s">`, "", 1), "</form>", "", 1),
		"form closed":    strings.Replace(button, `<button`, `</form><button`, 1),
		"form= unknown":  strings.Replace(button, ` formaction="/s/pick"`, ` form="nope"`, 1),
	}
	for name, src := range buttons {
		if _, bad := failed(src); !bad {
			t.Errorf("%s: not caught", name)
		}
	}
	_, forms, controls := checkInPlace(func(string, ...any) {}, "plain", `<form action="/c" hx-post="/c" hx-target="#x"></form><select hx-post="/d"></select><form action="/e"></form><button hx-post="/f">F</button>`)
	if len(forms) != 1 || forms[0] != "/c" {
		t.Errorf("plain htmx forms %q, want [/c]", forms)
	}
	if strings.Join(controls, " ") != "/d /f" {
		t.Errorf("plain htmx controls %q, want [/d /f]", controls)
	}
}
