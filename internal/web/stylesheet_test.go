package web

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// cssRule is one style rule of a stylesheet part: where it is, the @media,
// @container and @supports it sits in, its selectors and its declarations.
type cssRule struct {
	file, context string
	line          int
	selectors     []string
	decls         []cssProperty
}

// blankComments replaces each comment with spaces, keeping its line breaks,
// so positions still give the right line.
func blankComments(css string) string {
	return cssComment.ReplaceAllStringFunc(css, func(c string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, c)
	})
}

// cssEnd returns the index of the first of stops at depth 0 from i, skipping
// strings and anything inside brackets, or len(s).
func cssEnd(s string, i int, stops string) int {
	depth := 0
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth == 0 && strings.IndexByte(stops, c) >= 0:
			return i
		}
	}
	return len(s)
}

// cssBlockEnd returns the index of the brace that closes the one at open.
func cssBlockEnd(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			for i++; i < len(s) && s[i] != c; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// cssSquash collapses runs of white space outside strings.
func cssSquash(s string) string {
	var b strings.Builder
	quote, space := byte(0), false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			b.WriteByte(c)
			if c == quote {
				quote = 0
			}
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			space = true
			continue
		case c == '"' || c == '\'':
			quote = c
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteByte(c)
	}
	return b.String()
}

// parseCSS reads the style rules of one stylesheet part. A cascade layer
// adds nothing to a rule's context; @font-face and @keyframes are skipped.
func parseCSS(file, css string) []cssRule {
	css = blankComments(css)
	var out []cssRule
	var walk func(from, to int, context string)
	walk = func(from, to int, context string) {
		for i := from; i < to; {
			end := cssEnd(css[:to], i, "{;")
			prelude := cssSquash(css[i:end])
			if end >= to || css[end] == ';' {
				i = end + 1
				continue
			}
			close := cssBlockEnd(css, end)
			switch {
			case prelude == "":
			case strings.HasPrefix(prelude, "@layer"):
				walk(end+1, close, context)
			case strings.HasPrefix(prelude, "@media"), strings.HasPrefix(prelude, "@container"), strings.HasPrefix(prelude, "@supports"):
				walk(end+1, close, strings.TrimSpace(context+" "+prelude))
			case strings.HasPrefix(prelude, "@"):
			default:
				start := end - len(strings.TrimLeft(css[i:end], " \t\r\n"))
				r := cssRule{file: file, context: context, line: 1 + strings.Count(css[:start], "\n"), selectors: splitTopLevel(prelude, ',')}
				body := css[end+1 : close]
				for j := 0; j < len(body); {
					k := cssEnd(body, j, ";")
					if name, value, ok := strings.Cut(body[j:k], ":"); ok {
						r.decls = append(r.decls, cssProperty{Name: strings.ToLower(strings.TrimSpace(name)), Value: cssSquash(value)})
					}
					j = k + 1
				}
				out = append(out, r)
			}
			i = close + 1
		}
	}
	walk(0, len(css), "")
	return out
}

// stylesheetRules reads every part of the stylesheet.
func stylesheetRules(t *testing.T) []cssRule {
	t.Helper()
	var out []cssRule
	for _, p := range stylesheetParts {
		body, err := staticFS.ReadFile("static/css/" + p.File)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, parseCSS(p.File, string(body))...)
	}
	if len(out) < 1000 {
		t.Fatalf("read only %d rules; the parser no longer fits the stylesheet", len(out))
	}
	return out
}

// cssBox are the four sides a one-to-four value box shorthand sets, in the
// order its values name them, as logical sides in a left-to-right,
// top-to-bottom page.
var cssBox = []string{"block-start", "inline-end", "block-end", "inline-start"}

// cssShorthands are the shorthands the conflict guard expands, each to its
// longhands. A positional shorthand gives each longhand one of its values:
// a box takes one to four (top, right, bottom, left), a pair one or two. The
// rest give every longhand the whole declaration.
var cssShorthands = map[string]struct {
	longhands []string
	box, pair bool
}{
	"padding":        {longhands: cssSides("padding-", ""), box: true},
	"margin":         {longhands: cssSides("margin-", ""), box: true},
	"inset":          {longhands: cssSides("inset-", ""), box: true},
	"border-width":   {longhands: cssSides("border-", "-width"), box: true},
	"border-style":   {longhands: cssSides("border-", "-style"), box: true},
	"border-color":   {longhands: cssSides("border-", "-color"), box: true},
	"padding-block":  {longhands: []string{"padding-block-start", "padding-block-end"}, pair: true},
	"padding-inline": {longhands: []string{"padding-inline-start", "padding-inline-end"}, pair: true},
	"margin-block":   {longhands: []string{"margin-block-start", "margin-block-end"}, pair: true},
	"margin-inline":  {longhands: []string{"margin-inline-start", "margin-inline-end"}, pair: true},
	"inset-block":    {longhands: []string{"inset-block-start", "inset-block-end"}, pair: true},
	"inset-inline":   {longhands: []string{"inset-inline-start", "inset-inline-end"}, pair: true},
	"gap":            {longhands: []string{"row-gap", "column-gap"}, pair: true},
	"overflow":       {longhands: []string{"overflow-x", "overflow-y"}, pair: true},
	"place-items":    {longhands: []string{"align-items", "justify-items"}, pair: true},
	"border":         {longhands: cssBorderLonghands(cssBox...)},
	"border-block":   {longhands: cssBorderLonghands("block-start", "block-end")},
	"border-inline":  {longhands: cssBorderLonghands("inline-start", "inline-end")},
	"background": {longhands: []string{"background-color", "background-image", "background-position", "background-size",
		"background-repeat", "background-attachment", "background-origin", "background-clip"}},
}

func cssSides(prefix, suffix string) []string {
	var out []string
	for _, s := range cssBox {
		out = append(out, prefix+s+suffix)
	}
	return out
}

func cssBorderLonghands(sides ...string) []string {
	var out []string
	for _, s := range sides {
		for _, p := range []string{"-width", "-style", "-color"} {
			out = append(out, "border-"+s+p)
		}
	}
	return out
}

// cssLonghands gives the longhands a declaration sets, each with the value
// it gets. A positional shorthand whose values do not fit its form, and a
// whole-value shorthand, give every longhand the declaration itself, so two
// of them agree only when they are the same.
func cssLonghands(d cssProperty) []cssProperty {
	sh, ok := cssShorthands[d.Name]
	if !ok {
		return []cssProperty{d}
	}
	whole := d.Name + ": " + d.Value
	values := splitTopLevel(d.Value, ' ')
	pick := func(int) string { return whole }
	switch n := len(values); {
	case sh.box && n >= 1 && n <= 4:
		// top, right, bottom, left: a missing side copies its opposite.
		idx := [][]int{{0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}[n-1]
		pick = func(i int) string { return values[idx[i]] }
	case sh.pair && (n == 1 || n == 2):
		pick = func(i int) string { return values[min(i, n-1)] }
	}
	out := make([]cssProperty, len(sh.longhands))
	for i, l := range sh.longhands {
		out[i] = cssProperty{l, pick(i)}
	}
	return out
}

// cssNormal drops the white space that does not change what a selector or
// an at-rule's condition means, so `.a>.b` and `.a > .b`, or
// `(min-width:40rem)` and `(min-width: 40rem)`, compare equal. A space
// before a colon stays: `.a :hover` is not `.a:hover`.
func cssNormal(s string) string {
	s = cssSquash(s)
	var b strings.Builder
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ' ':
			prev, next := byte(0), byte(0)
			if b.Len() > 0 {
				prev = b.String()[b.Len()-1]
			}
			if i+1 < len(s) {
				next = s[i+1]
			}
			if strings.IndexByte(">+~,(:", prev) >= 0 || strings.IndexByte(">+~,()", next) >= 0 {
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// cssConflict is one conflict the guard finds. key names it by context,
// selector, and each side's file and property, without lines or values, so
// an allowed one stays allowed while the lines around it move.
type cssConflict struct{ key, msg string }

// cssConflicts lists each selector that two rules, in one @media, @container
// and @supports context, give two values for one property. One component
// has one rule (DESIGN 11), so a second rule that restyles it is a mistake.
// Two values in one rule are a fallback and allowed. Shorthands count as
// the longhands they set, so `padding` and a later `padding-inline` meet.
func cssConflicts(rules []cssRule) []cssConflict {
	type set struct {
		value, name, decl, file, at string
	}
	seen := map[string]set{}
	var out []cssConflict
	for _, r := range rules {
		at := fmt.Sprintf("%s:%d", r.file, r.line)
		context := cssNormal(r.context)
		for _, sel := range r.selectors {
			nsel := cssNormal(sel)
			for _, d := range r.decls {
				decl := d.Name + ": " + d.Value
				reported := map[string]bool{}
				for _, l := range cssLonghands(d) {
					key := context + " | " + nsel + " | " + l.Name
					prev, ok := seen[key]
					seen[key] = set{l.Value, d.Name, decl, r.file, at}
					if !ok || prev.value == l.Value || prev.at == at || reported[prev.decl] {
						continue
					}
					reported[prev.decl] = true
					where := sel
					if r.context != "" {
						where += " inside " + r.context
					}
					out = append(out, cssConflict{
						key: strings.TrimSpace(context+" "+nsel) + " | " + prev.file + " " + prev.name + " | " + r.file + " " + d.Name,
						msg: fmt.Sprintf("%s: %s sets %q, and %s sets %q", where, prev.at, prev.decl, at, decl),
					})
				}
			}
		}
	}
	return out
}

// tokenFamilies are the properties each group of size tokens is for.
var tokenFamilies = []struct {
	prefix string
	props  *regexp.Regexp
}{
	{"--space-", regexp.MustCompile(`^(?:margin|padding)(?:-|$)|^(?:row-|column-)?gap$`)},
	{"--text-", regexp.MustCompile(`^font-size$`)},
	{"--radius", regexp.MustCompile(`radius$`)},
}

var cssLength = regexp.MustCompile(`(?:^|[\s(,*/+-])(\d*\.?\d+)(rem|px)\b`)

// cssPixels gives a length in CSS pixels at the default 16 px text size.
func cssPixels(number, unit string) float64 {
	n, _ := strconv.ParseFloat(number, 64)
	if unit == "rem" {
		return n * 16
	}
	return n
}

// rawTokenValues lists each raw spacing, font size or radius whose length
// a token already names, in the same unit or as its pixel equivalent, unless
// allow lists it by "file selector property".
func rawTokenValues(rules []cssRule, tokens []cssProperty, allow map[string]string) []string {
	named := map[string]map[float64]string{}
	for _, f := range tokenFamilies {
		named[f.prefix] = map[float64]string{}
		for _, tok := range tokens {
			if m := cssLength.FindStringSubmatch(" " + tok.Value); strings.HasPrefix(tok.Name, f.prefix) && m != nil && strings.TrimSpace(m[0]) == tok.Value {
				named[f.prefix][cssPixels(m[1], m[2])] = tok.Name
			}
		}
	}
	var out []string
	for _, r := range rules {
		for _, d := range r.decls {
			for _, f := range tokenFamilies {
				if strings.HasPrefix(d.Name, "--") || !f.props.MatchString(d.Name) {
					continue
				}
				for _, m := range cssLength.FindAllStringSubmatch(d.Value, -1) {
					tok, ok := named[f.prefix][cssPixels(m[1], m[2])]
					if !ok {
						continue
					}
					for _, sel := range r.selectors {
						if _, ok := allow[r.file+" "+sel+" "+d.Name]; !ok {
							out = append(out, fmt.Sprintf("%s:%d: %s { %s: %s } has %s%s where %s exists", r.file, r.line, sel, d.Name, d.Value, m[1], m[2], tok))
						}
					}
				}
			}
		}
	}
	return out
}

// rawValueExceptions are the deliberate raw values, by part, selector and
// property, each with its reason.
var rawValueExceptions = map[string]string{
	"plates.css main > .panel.danger-zone padding-block-start": "room for the hazard stripe, which is 8 px at any text size",
}

// layerFaults lists each part that is not one block in its layer, and the
// first part if it does not open by declaring the layer order: the distinct
// layers of parts, in the order they first appear. A part whose layer the
// first does not declare fails, since the first's line no longer matches.
func layerFaults(parts []stylesheetPart, read func(file string) (string, error)) []string {
	var layers []string
	for _, p := range parts {
		if !slices.Contains(layers, p.Layer) {
			layers = append(layers, p.Layer)
		}
	}
	order := "@layer " + strings.Join(layers, ", ") + ";"
	var out []string
	for i, p := range parts {
		body, err := read(p.File)
		if err != nil {
			out = append(out, err.Error())
			continue
		}
		// Each part is one block in its layer; the first also names the order.
		want := "@layer " + p.Layer + " {"
		if i == 0 {
			want = order + "\n\n" + want
		}
		if css := strings.TrimSpace(blankComments(body)); !strings.HasPrefix(css, want) || !strings.HasSuffix(css, "}") || cssBlockEnd(css, strings.Index(css, want)+len(want)-1) != len(css)-1 {
			if i == 0 {
				out = append(out, fmt.Sprintf("%s does not open with %q and then one block in @layer %s", p.File, order, p.Layer))
			} else {
				out = append(out, fmt.Sprintf("%s is not one block in @layer %s", p.File, p.Layer))
			}
		}
	}
	return out
}

func TestStylesheetPartsAreListed(t *testing.T) {
	var onDisk []string
	err := fs.WalkDir(staticFS, "static/css", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			onDisk = append(onDisk, strings.TrimPrefix(p, "static/css/"))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, p := range stylesheetParts {
		listed = append(listed, p.File)
	}
	for _, f := range layerFaults(stylesheetParts, func(file string) (string, error) {
		body, err := staticFS.ReadFile("static/css/" + file)
		return string(body), err
	}) {
		t.Error(f)
	}
	slices.Sort(onDisk)
	slices.Sort(listed)
	if !slices.Equal(onDisk, listed) {
		t.Errorf("static/css holds %v, but stylesheetParts lists %v", onDisk, listed)
	}
}

// Pages load one foreman.css joined from the parts, and no part on its own.
func TestStylesheetServedJoined(t *testing.T) {
	r := newTestRenderer(t)
	css, err := stylesheet()
	if err != nil {
		t.Fatal(err)
	}
	if got := r.static[stylesheetName]; string(got.body) != string(css) || got.contentType != staticTypes[".css"] {
		t.Errorf("%s is not the joined stylesheet (%d bytes, want %d)", stylesheetName, len(got.body), len(css))
	}
	if !strings.HasPrefix(string(css), "/* css/tokens.css */") {
		t.Errorf("the joined stylesheet does not open with the tokens: %.60q", css)
	}
	for name := range r.static {
		if strings.HasPrefix(name, "css/") {
			t.Errorf("%s is served on its own", name)
		}
	}
}

func TestStylesheetHasNoConflictingRules(t *testing.T) {
	for _, c := range cssConflicts(stylesheetRules(t)) {
		t.Error(c.msg)
	}
}

func TestStylesheetUsesSizeTokens(t *testing.T) {
	css, err := stylesheet()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rawTokenValues(stylesheetRules(t), rootProperties(string(css)), rawValueExceptions) {
		t.Error(c)
	}
}

// The log lines' own sheet, linked inside the log box's shadow root (DESIGN
// 8.5, 11), is held to the same rules: no conflicts and the size tokens.
func TestLogStylesheetFollowsTheGuard(t *testing.T) {
	css, err := stylesheet()
	if err != nil {
		t.Fatal(err)
	}
	body, err := staticFS.ReadFile("static/log.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := parseCSS("log.css", string(body))
	if len(rules) < 20 {
		t.Fatalf("read only %d rules from log.css", len(rules))
	}
	for _, c := range cssConflicts(rules) {
		t.Error(c.msg)
	}
	for _, c := range rawTokenValues(rules, rootProperties(string(css)), rawValueExceptions) {
		t.Error(c)
	}
}

// The guard catches what it is for: a second rule that restyles a
// component, and a raw value a token names.
func TestStylesheetGuardCatchesPlantedMistakes(t *testing.T) {
	planted := `@layer components {
.button { min-block-size: 2.75rem; color: red; }
@media (min-width: 40rem) { .button { min-block-size: 3rem; } }
.field, .button { color: red; }
.button:hover { color: blue; }
.button {
  min-block-size: 3rem;
}
.fallback { block-size: 100vh; block-size: 100dvh; }
.hint { margin-block: 0.5rem 2px; font-size: 13px; border-radius: 0.2em; }
}`
	rules := parseCSS("planted.css", planted)
	got := cssConflicts(rules)
	if len(got) != 1 || !strings.Contains(got[0].msg, `planted.css:2 sets "min-block-size: 2.75rem"`) || !strings.Contains(got[0].msg, "planted.css:6") {
		t.Errorf("want one conflict, .button's min-block-size at lines 2 and 6; got %v", got)
	}
	tokens := []cssProperty{{"--space-2", "0.5rem"}, {"--text-xs", "0.8125rem"}, {"--radius", "3px"}}
	raw := rawTokenValues(rules, tokens, nil)
	if len(raw) != 2 || !strings.Contains(raw[0], "0.5rem where --space-2") || !strings.Contains(raw[1], "13px where --text-xs") {
		t.Errorf("want the 0.5rem margin and the 13 px font size; got %q", raw)
	}
	if raw := rawTokenValues(rules, tokens, map[string]string{"planted.css .hint margin-block": "a reason", "planted.css .hint font-size": "a reason"}); len(raw) != 0 {
		t.Errorf("allowed values are still reported: %q", raw)
	}
}

// A shorthand meets its longhands: padding and a later padding-inline, or
// background and a later background-color, conflict, unless the values a
// longhand gets agree. Spacing in a selector or condition does not hide a
// second rule.
func TestStylesheetGuardCatchesShorthandAndSpacing(t *testing.T) {
	planted := `@layer components {
.x { padding: 0; background: red; gap: 1rem; }
.x { padding-inline: 1rem; }
.x { background-color: blue; }
.x { row-gap: 1rem; }
.y { padding: 0 1rem; margin: 0; margin-block-end: 1rem; }
.y { padding-inline: 1rem; }
.a > .b { color: red; }
.a>.b { color: blue; }
@media (min-width:40rem) { .c { color: red; } }
@media (min-width: 40rem) { .c { color: blue; } }
.d :hover { color: red; }
.d:hover { color: blue; }
}`
	var got []string
	for _, c := range cssConflicts(parseCSS("planted.css", planted)) {
		got = append(got, c.msg)
	}
	want := []string{
		`.x: planted.css:2 sets "padding: 0", and planted.css:3 sets "padding-inline: 1rem"`,
		`.x: planted.css:2 sets "background: red", and planted.css:4 sets "background-color: blue"`,
		`.a>.b: planted.css:8 sets "color: red", and planted.css:9 sets "color: blue"`,
		`.c inside @media (min-width: 40rem): planted.css:10 sets "color: red", and planted.css:11 sets "color: blue"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got conflicts\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for d, want := range map[cssProperty][]cssProperty{
		{"margin", "1px 2px 3px"}: {{"margin-block-start", "1px"}, {"margin-inline-end", "2px"}, {"margin-block-end", "3px"}, {"margin-inline-start", "2px"}},
		{"gap", "1rem"}:           {{"row-gap", "1rem"}, {"column-gap", "1rem"}},
		{"overflow", "auto clip"}: {{"overflow-x", "auto"}, {"overflow-y", "clip"}},
		{"color", "red"}:          {{"color", "red"}},
	} {
		if got := cssLonghands(d); !slices.Equal(got, want) {
			t.Errorf("%s: %s gives %v, want %v", d.Name, d.Value, got, want)
		}
	}
}

// The layer order is the distinct layers of the parts, so a part in a layer
// the first part does not declare fails.
func TestStylesheetGuardCatchesUndeclaredLayer(t *testing.T) {
	files := map[string]string{
		"a.css": "@layer tokens, base;\n\n@layer tokens {\n:root { --x: 1; }\n}\n",
		"b.css": "/* b */\n@layer base { p { margin: 0; } }\n",
		"c.css": "@layer extra { p { color: red; } }\n",
	}
	read := func(f string) (string, error) { return files[f], nil }
	if got := layerFaults([]stylesheetPart{{"a.css", "tokens"}, {"b.css", "base"}}, read); len(got) != 0 {
		t.Errorf("declared layers fail: %q", got)
	}
	got := layerFaults([]stylesheetPart{{"a.css", "tokens"}, {"b.css", "base"}, {"c.css", "extra"}}, read)
	if len(got) != 1 || !strings.Contains(got[0], `a.css does not open with "@layer tokens, base, extra;"`) {
		t.Errorf("want a.css to fail for not declaring extra; got %q", got)
	}
	if got := layerFaults([]stylesheetPart{{"a.css", "tokens"}, {"c.css", "base"}}, read); len(got) != 1 || got[0] != "c.css is not one block in @layer base" {
		t.Errorf("want c.css in the wrong layer to fail; got %q", got)
	}
}

// cssSubject returns the last compound selector of sel: what the rule styles.
func cssSubject(sel string) string {
	start, depth := 0, 0
	for i := 0; i < len(sel); i++ {
		switch c := sel[i]; c {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ' ', '>', '+', '~':
			if depth == 0 {
				start = i + 1
			}
		}
	}
	return sel[start:]
}

var cssClassName = regexp.MustCompile(`^-?[A-Za-z_][\w-]*`)

// subjectClasses lists the classes of sel's subject compound. A class inside
// :is() or :where() counts when it is in the subject of an argument; one
// inside :not(), :has(), any other function or an attribute selector does
// not, since the element need not carry it.
func subjectClasses(sel string) []string {
	s := cssSubject(strings.TrimSpace(sel))
	var out []string
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '.':
			if m := cssClassName.FindString(s[i+1:]); m != "" {
				out = append(out, m)
				i += len(m)
			}
		case '[', '(':
			end := i + 1 + cssEnd(s[i+1:], 0, "])")
			if s[i] == '(' && (strings.HasSuffix(s[:i], ":is") || strings.HasSuffix(s[:i], ":where")) {
				for _, arg := range splitTopLevel(s[i+1:min(end, len(s))], ',') {
					out = append(out, subjectClasses(arg)...)
				}
			}
			i = end
		}
	}
	return out
}

var cssVarUse = regexp.MustCompile(`var\(\s*(--[\w-]+)`)

// pageRestyles lists each page rule that restyles a shared component, as
// "file selector": a selector whose subject carries a class some shared
// part's subject carries, in a rule that sets a property. A custom property
// counts only when a shared part reads it.
func pageRestyles(rules []cssRule, isPage func(file string) bool) []string {
	shared, read := map[string]bool{}, map[string]bool{}
	for _, r := range rules {
		if isPage(r.file) {
			continue
		}
		for _, sel := range r.selectors {
			for _, c := range subjectClasses(sel) {
				shared[c] = true
			}
		}
		for _, d := range r.decls {
			for _, m := range cssVarUse.FindAllStringSubmatch(d.Value, -1) {
				read[m[1]] = true
			}
		}
	}
	var out []string
	for _, r := range rules {
		if !isPage(r.file) || !slices.ContainsFunc(r.decls, func(d cssProperty) bool {
			return !strings.HasPrefix(d.Name, "--") || read[d.Name]
		}) {
			continue
		}
		for _, sel := range r.selectors {
			if slices.ContainsFunc(subjectClasses(sel), func(c string) bool { return shared[c] }) {
				out = append(out, r.file+" "+sel)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func isPagePart(file string) bool {
	return slices.Contains(stylesheetParts, stylesheetPart{file, "pages"})
}

// A shared look changes in its shared part, never from a page (WORKFLOW,
// "Where CSS goes"). The list holds the restyles that predate the rule; it
// only shrinks.
func TestPagePartsDoNotRestyleSharedComponents(t *testing.T) {
	got := pageRestyles(stylesheetRules(t), isPagePart)
	for _, r := range got {
		if _, ok := pageRestylesToFix[r]; !ok {
			t.Errorf("%s restyles a shared component from a page part; change the shared part instead (WORKFLOW, \"Where CSS goes\")", r)
		}
	}
	for r := range pageRestylesToFix {
		if !slices.Contains(got, r) {
			t.Errorf("%s no longer restyles a shared component; remove it from pageRestylesToFix", r)
		}
	}
}

// The restyle guard catches a page rule on a shared class, and lets a page's
// own class, a :not() or :has() of a shared class, and an unread custom
// property pass.
func TestRestyleGuardCatchesPlantedMistakes(t *testing.T) {
	rules := append(parseCSS("shared.css", `@layer components {
.button { color: var(--button-ink); }
.panel .note { margin: 0; }
}`), parseCSS("page.css", `@layer pages {
.x .button { color: red; }
.x .button-hint, .x .panel { color: red; }
.mine:not(.button), .mine:has(.button), .button .mine { color: red; }
:is(.a, .x .note)::after { content: ""; }
.x .button { --own: 1; }
.y .button { --button-ink: red; }
.z .button:not(:hover) {}
}`)...)
	got := pageRestyles(rules, func(f string) bool { return f == "page.css" })
	want := []string{"page.css .x .button", "page.css .y .button", "page.css :is(.a, .x .note)::after"}
	if !slices.Equal(got, want) {
		t.Errorf("got restyles %q, want %q", got, want)
	}
}

// pageRestylesToFix are the page rules that restyled a shared component when
// the rule against it came in, as "file selector", each with the issue that
// moves it into its shared part or a page-only class. Remove an entry when
// its rule goes; add none.
var pageRestylesToFix = map[string]string{
	"pages/design.css .design-menu-open .row-menu__panel":                                                             "#1017",
	"pages/design.css .design-pane .server-grid > .panel:has(.section-head)":                                          "#1017",
	"pages/generate.css #preset-box + .field > .error":                                                                "#1017",
	"pages/generate.css #preset-box + .field > .hint":                                                                 "#1017",
	"pages/generate.css #preset-box + .field > .inline-row":                                                           "#1017",
	"pages/generate.css #preset-box > .field":                                                                         "#1017",
	"pages/generate.css #preset-box > .field > .error":                                                                "#1017",
	"pages/generate.css #preset-box > .message":                                                                       "#1017",
	"pages/generate.css .autoplace > legend .check":                                                                   "#1017",
	"pages/generate.css .autoplace--all > .hint":                                                                      "#1017",
	"pages/generate.css .gen-settings > .field:has(#generate-download)":                                               "#1017",
	"pages/generate.css .gen-settings > .field:has(#generate-name)":                                                   "#1017",
	"pages/generate.css .gen-settings > .field:has(#generate-name) > .error":                                          "#1017",
	"pages/generate.css .gen-start > #favorite-chooser > .actions":                                                    "#1017",
	"pages/generate.css .generate > .form-foot":                                                                       "#1017",
	"pages/generate.css .hint.mod-origin":                                                                             "#1017",
	"pages/generate.css .icon-button.large-view__to-starmap":                                                          "#1017",
	"pages/generate.css .js-on .mode-panel details > .field":                                                          "#1017",
	"pages/generate.css .js-on .step > .field__head":                                                                  "#1017",
	"pages/generate.css .js-on :is(#map-settings, #large-settings) .autoplace .step > .field__head":                   "#1017",
	"pages/generate.css .js-on :is(#map-settings, #large-settings) .autoplace .step > .field__head > .tip":            "#1017",
	"pages/generate.css .js-on :is(#map-settings, #large-settings) .autoplace > :is(.autoplace__also, .hint)":         "#1017",
	"pages/generate.css .large-view__head > .hint.large-view__keys":                                                   "#1017",
	"pages/generate.css .large-view__toast .message":                                                                  "#1017",
	"pages/generate.css .large-view__toast .message::before":                                                          "#1017",
	"pages/generate.css .large-view__toast > .icon-button":                                                            "#1017",
	"pages/generate.css .large-view__wait .working__text":                                                             "#1017",
	"pages/generate.css .large-view__wait > .working":                                                                 "#1017",
	"pages/generate.css .large-view__zoom > .icon-button":                                                             "#1017",
	"pages/generate.css .large-view__zoom > .icon-button + .icon-button":                                              "#1017",
	"pages/generate.css .mod-settings-group > .setting-row__body":                                                     "#1017",
	"pages/generate.css .mod-settings-group.setting-row":                                                              "#1017",
	"pages/generate.css .mod-settings-values.setting-row__body":                                                       "#1017",
	"pages/generate.css .mod-settings.htmx-request .wait":                                                             "#1017",
	"pages/generate.css .mode-panel details > .field":                                                                 "#1017",
	"pages/generate.css .mode-panel input.mono":                                                                       "#1017",
	"pages/generate.css .mode-panel textarea.mono":                                                                    "#1017",
	"pages/generate.css .ms-group .inline-row:not(.field__head)":                                                      "#1017",
	"pages/generate.css .picture-actions #preview-chart-offer > .button":                                              "#1017",
	"pages/generate.css .picture-actions #preview-chart-offer > .tip":                                                 "#1017",
	"pages/generate.css .preview-status .working__text":                                                               "#1017",
	"pages/generate.css .version-fields > .disclosure":                                                                "#1017",
	"pages/generate.css .version-fields > .field:has(#generate-space-age)":                                            "#1017",
	"pages/generate.css .version-fields > .field:has(#generate-version-select)":                                       "#1017",
	"pages/generate.css .work-slot.htmx-request":                                                                      "#1017",
	"pages/generate.css :has(> #preset-box + .field) > :is(#preset-box, #preset-box + .field)":                        "#1017",
	"pages/generate.css :is(.generate, .mod-settings-group) .field > :is(.hint, label, legend)":                       "#1017",
	"pages/generate.css :is(.generate, .mod-settings-group) .field > label.check + .hint":                             "#1017",
	"pages/generate.css :is(.preview-status, .large-view__wait) .working__bar":                                        "#1017",
	"pages/generate.css :is(.preview-status, .large-view__wait) > .working":                                           "#1017",
	"pages/mods.css #main .mods-bar .mods-find .inline-row":                                                           "#1017",
	"pages/mods.css #main section[data-view=\"installed\"].panel > .section-head":                                     "#1017",
	"pages/mods.css #main section[data-view=\"installed\"].panel > .section-head > .section-head__action:not(:empty)": "#1017",
	"pages/mods.css #main section[data-view=\"installed\"].panel > :is(.section-head, #mod-status)":                   "#1017",
	"pages/mods.css .button--icon.plan-panel__remove":                                                                 "#1017",
	"pages/mods.css .button--icon.plan-panel__remove::after":                                                          "#1017",
	"pages/mods.css .button--icon.plan-panel__remove::before":                                                         "#1017",
	"pages/mods.css .button--icon.plan-panel__remove:hover":                                                           "#1017",
	"pages/mods.css .button--icon.plan-panel__remove:hover::after":                                                    "#1017",
	"pages/mods.css .section-head:has(> #mod-update-all)":                                                             "#1017",
	"pages/mods.css .mod-actions .button:not(.row-menu__toggle)":                                                      "#1017",
	"pages/mods.css .mod-list .mod-actions .button:not(.row-menu__toggle)":                                            "#1017",
	"pages/mods.css .mod-list .mod-actions > .row-menu":                                                               "#1017",
	"pages/mods.css .mod-list td .mod-actions .button":                                                                "#1017",
	"pages/mods.css .mod-list td .mod-actions .row-menu__panel":                                                       "#1017",
	"pages/mods.css .mod-list td .mod-actions > .row-menu":                                                            "#1017",
	"pages/mods.css .mod-rail .split__rail .actions > .button":                                                        "#1017",
	"pages/mods.css .mod-rail[open]:not([data-wide]) > .split__rail":                                                  "#1017",
	"pages/mods.css .mods-bar .mods-find form .field":                                                                 "#1017",
	"pages/mods.css .mods-main > section:has(> #sync-heading) > .actions":                                             "#1017",
	"pages/mods.css .mods-main > section:has(> #sync-heading) > :is(.sync-reason, #sync-state, .empty)":               "#1017",
	"pages/mods.css .plan-panel__clear .button--quiet":                                                                "#1017",
	"pages/mods.css .plan-panel__clear .button--quiet:hover":                                                          "#1017",
	"pages/mods.css .plan-panel__go .button":                                                                          "#1017",
	"pages/mods.css .result-pager .button":                                                                            "#1017",
	"pages/mods.css .split--mods > .panel":                                                                            "#1017",
	"pages/mods.css .split.split--mods":                                                                               "#1017",
	"pages/server.css #act-update-all > .count":                                                                       "#1017",
	"pages/server.css #main > .status-card.plate.card":                                                                "#1017",
	"pages/server.css #server-title .state":                                                                           "#1017",
	"pages/server.css .console-form > .required-note":                                                                 "#1017",
	"pages/server.css .console-past > summary .count":                                                                 "#1017",
	"pages/server.css .console-row .button":                                                                           "#1017",
	"pages/server.css .danger-row > .hint":                                                                            "#1017",
	"pages/server.css .facts.stat-grid":                                                                               "#1017",
	"pages/server.css .facts.stat-grid dd .unit":                                                                      "#1017",
	"pages/server.css .join .button--quiet":                                                                           "#1017",
	"pages/server.css .log-frame > .button":                                                                           "#1017",
	"pages/server.css .log-frame > .button[hidden]":                                                                   "#1017",
	"pages/server.css .player-actions .badge":                                                                         "#1017",
	"pages/server.css .player-actions > .actions":                                                                     "#1017",
	"pages/server.css .player-actions:not([open]) > .actions":                                                         "#1017",
	"pages/server.css .server-actions:has(> :is(.server-act--restart, [data-design-icon=\"restart\"])):has(> :is(.server-act--stop, [data-design-icon=\"stop\"])) :is(.button, :is(.server-force-stop, .design-force-stop))": "#1017",
	"pages/server.css .server-grid > .panel":                                                     "#1017",
	"pages/server.css .server-players tbody td.num":                                              "#1017",
	"pages/server.css .server-players td > .hint":                                                "#1017",
	"pages/server.css .server-players td.num":                                                    "#1017",
	"pages/server.css .shortcuts.card":                                                           "#1017",
	"pages/server.css .status-card .facts--inline":                                               "#1017",
	"pages/server.css .status-card .facts--inline dd .unit":                                      "#1017",
	"pages/server.css .status-card.plate":                                                        "#1017",
	"pages/server.css .status-card.plate .facts-block > [sse-swap=\"facts\"] > .facts.stat-grid": "#1017",
	"pages/server.css .status-card.plate > .plate__band":                                         "#1017",
	"pages/server.css .status-card.plate::before":                                                "#1017",
	"pages/server.css .steps > li > .working":                                                    "#1017",
	"pages/server.css .terminal #console-panel > .console-form > .hint":                          "#1017",
	"pages/server.css .terminal .log-frame > .button":                                            "#1017",
	"pages/server.css .terminal .log-frame > .button:not(:active)":                               "#1017",
	"pages/server.css .terminal .log-frame > .button[hidden]":                                    "#1017",
	"pages/server.css .terminal > .panel":                                                        "#1017",
	"pages/server.css .terminal__log > .hint":                                                    "#1017",
	"pages/server.css :is(.button--icon, .server-actions :is(a, button), :is(.server-force-stop, .design-force-stop))::before": "#1017",
	"pages/server.css table:has(.player-actions) th.num":                                                                       "#1017",
	"pages/server.css tr:has(> td > .player-actions) > td.num":                                                                 "#1017",
	"pages/server.css tr:has(> td > .player-actions[open]) > td.num":                                                           "#1017",
	"pages/settings.css #connected-heading + .hint":                                                                            "#1017",
	"pages/settings.css .audit-filter > .actions":                                                                              "#1017",
	"pages/settings.css .audit-filter > .field":                                                                                "#1017",
	"pages/settings.css .audit-table .audit-token .badge":                                                                      "#1017",
	"pages/settings.css .audit-token .badge":                                                                                   "#1017",
	"pages/settings.css .form-foot:has(> #settings-unsaved:not(:empty))":                                                       "#1017",
	"pages/settings.css .panel.setting-row:has(> .setting-row__head #public-mods-shares-heading)":                              "#1017",
	"pages/settings.css .setting-check > .hint":                                                                                "#1017",
	"pages/settings.css .settings > .required-note":                                                                            "#1017",
	"pages/settings.css .settings-main .setting-row__body":                                                                     "#1017",
	"pages/settings.css .settings-main > section.panel[hidden]":                                                                "#1017",
	"pages/settings.css .split.token-created-layout":                                                                           "#1017",
	"pages/settings.css .token-card > .actions":                                                                                "#1017",
	"pages/settings.css .token-card > .facts":                                                                                  "#1017",
	"pages/settings.css .token-create > .field":                                                                                "#1017",
	"pages/settings.css .token-created .exchange":                                                                              "#1017",
	"pages/settings.css .token-created .field > .message":                                                                      "#1017",
	"pages/settings.css .token-list .button--risky:not(:hover, :focus-visible)":                                                "#1017",
	"pages/settings.css .token-list--users > .token-card > .actions":                                                           "#1017",
	"pages/settings.css .token-list--users > .token-card > .facts":                                                             "#1017",
	"pages/settings.css .token-use .exchange":                                                                                  "#1017",
	"pages/settings.css .token-use > .message":                                                                                 "#1017",
	"pages/settings.css .webhook-list > li > .facts ~ .actions":                                                                "#1017",
	"pages/settings.css .webhook-list > li > .facts ~ .actions .button":                                                        "#1017",
	"pages/settings.css .webhook-list__title .ident":                                                                           "#1017",
	"pages/settings.css :is(.token-use, .token-created) .copy-field":                                                           "#1017",
	"pages/settings.css :is(.token-use, .token-created) .copy-field > .button":                                                 "#1017",
	"pages/settings.css form.general-grid.setting-rows":                                                                        "#1017",
	"pages/settings.css form.general-grid.setting-rows > .form-foot":                                                           "#1017",
	"pages/settings.css form.general-grid.setting-rows > .required-note":                                                       "#1017",
	"pages/settings.css form.general-grid.setting-rows > .setting-row":                                                         "#1017",
	"pages/worlds.css #archived-worlds .worlds > li > .facts ~ .actions":                                                       "#1017",
	"pages/worlds.css #favorite-chooser > .actions":                                                                            "#1017",
	"pages/worlds.css #main .save-list > tbody > tr > td:is(.num, :nth-child(3))":                                              "#1017",
	"pages/worlds.css #main .save-list > tbody > tr:not(:has(> td.save-load)) > td.num":                                        "#1017",
	"pages/worlds.css #main .world-layout__side .inline-row":                                                                   "#1017",
	"pages/worlds.css #main :is(.worlds > li > .facts, .worlds-head__facts)":                                                   "#1017",
	"pages/worlds.css #save-players-table td.num":                                                                              "#1017",
	"pages/worlds.css .favorite__body > .actions":                                                                              "#1017",
	"pages/worlds.css .favorite__body > .actions > .button":                                                                    "#1017",
	"pages/worlds.css .import-upload > .actions":                                                                               "#1017",
	"pages/worlds.css .import-upload > .field":                                                                                 "#1017",
	"pages/worlds.css .import-upload > .field.dropzone":                                                                        "#1017",
	"pages/worlds.css .live-chip > .badge":                                                                                     "#1017",
	"pages/worlds.css .live-chip > .state":                                                                                     "#1017",
	"pages/worlds.css .save-list .button":                                                                                      "#1017",
	"pages/worlds.css .save-list th.visually-hidden":                                                                           "#1017",
	"pages/worlds.css .save-name > .badge":                                                                                     "#1017",
	"pages/worlds.css .select-bar > .button":                                                                                   "#1017",
	"pages/worlds.css .select-bar ~ .actions":                                                                                  "#1017",
	"pages/worlds.css .snapshot-list .check":                                                                                   "#1017",
	"pages/worlds.css .snapshot-list .row-actions .button":                                                                     "#1017",
	"pages/worlds.css .snapshot-list td > .button":                                                                             "#1017",
	"pages/worlds.css .snapshot-list:has(.row-actions) .row-actions .button":                                                   "#1017",
	"pages/worlds.css .snapshot-list:has(.row-actions) .row-actions .button--icon":                                             "#1017",
	"pages/worlds.css .snapshot-list:has(.row-actions) td:first-child > .check":                                                "#1017",
	"pages/worlds.css .snapshot-list:has(.row-actions) td:first-child > .hint":                                                 "#1017",
	"pages/worlds.css .snapshot-list:has(.row-actions) td:first-child > .row-actions":                                          "#1017",
	"pages/worlds.css .world-layout__side .exchange .copy-field--block > textarea.exchange__value":                             "#1017",
	"pages/worlds.css .world-layout__side .exchange .copy-field--block > textarea.exchange__value:focus":                       "#1017",
	"pages/worlds.css .worlds > li > .facts":                                                                                   "#1017",
	"pages/worlds.css .worlds > li > .facts ~ .actions":                                                                        "#1017",
	"pages/worlds.css .worlds > li > .facts ~ .actions .button":                                                                "#1017",
	"pages/worlds.css :is(.import-upload, .import-folder) > details.disclosure":                                                "#1017",
}

// selectorNames lists the classes and ids sel names, as ".x" and "#y",
// anywhere in it but inside an attribute selector or a string.
func selectorNames(sel string) []string {
	var out []string
	for i := 0; i < len(sel); i++ {
		switch c := sel[i]; c {
		case '[':
			i += cssEnd(sel[i+1:], 0, "]") + 1
		case '"', '\'':
			for i++; i < len(sel) && sel[i] != c; i++ {
			}
		case '.', '#':
			if m := cssClassName.FindString(sel[i+1:]); m != "" {
				out = append(out, string(c)+m)
				i += len(m)
			}
		}
	}
	return out
}

// nameUsed reports whether src holds name as a whole word: not part of a
// longer class or id.
func nameUsed(src, name string) bool {
	word := func(b byte) bool {
		return b == '-' || b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for at := 0; ; {
		i := strings.Index(src[at:], name)
		if i < 0 {
			return false
		}
		i += at
		if (i == 0 || !word(src[i-1])) && (i+len(name) == len(src) || !word(src[i+len(name)])) {
			return true
		}
		at = i + 1
	}
}

// deadSelectorNames lists each class or id a rule names that src never
// uses, as "file:line .name", leaving out names that start with a prefix of
// built (made at run time; the prefix itself must appear in src).
func deadSelectorNames(rules []cssRule, src string, built map[string]string) []string {
	var out []string
	for _, r := range rules {
		for _, sel := range r.selectors {
		names:
			for _, n := range selectorNames(sel) {
				for p := range built {
					if strings.HasPrefix(n[1:], p) {
						continue names
					}
				}
				if !nameUsed(src, n[1:]) {
					out = append(out, fmt.Sprintf("%s:%d %s", r.file, r.line, n))
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// deadCustomProperties lists each custom property a rule sets that nothing
// reads, as "file:line --name". A read is a var() in any rule or in src (an
// inline style), or a script that names the property (getPropertyValue).
func deadCustomProperties(rules []cssRule, src string) []string {
	read := map[string]bool{}
	for _, r := range rules {
		for _, d := range r.decls {
			for _, m := range cssVarUse.FindAllStringSubmatch(d.Value, -1) {
				read[m[1]] = true
			}
		}
	}
	for _, m := range cssVarUse.FindAllStringSubmatch(src, -1) {
		read[m[1]] = true
	}
	var out []string
	for _, r := range rules {
		for _, d := range r.decls {
			if strings.HasPrefix(d.Name, "--") && !read[d.Name] && !nameRead(src, d.Name) {
				out = append(out, fmt.Sprintf("%s:%d %s", r.file, r.line, d.Name))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// nameRead reports whether a script asks the browser for the custom
// property name by its whole name.
func nameRead(src, name string) bool {
	return strings.Contains(src, `getPropertyValue("`+name+`")`) || strings.Contains(src, `getPropertyValue('`+name+`')`)
}

// webSources joins every template and script of this package, but the
// vendored ones, and the string literals of every Go file under internal/,
// which is where markup is written (the mod settings' rich text comes from
// internal/modsettings). Go comments and identifiers are left out, so a
// class named by a plain word is not "used" by prose; tests are left out
// too: a name only a test mentions styles nothing a person sees.
func webSources(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	read := func(root string, exts ...string) {
		fsys := os.DirFS(root)
		err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || p == "static/vendor") {
				return fs.SkipDir
			}
			if d.IsDir() || strings.HasSuffix(p, "_test.go") || !slices.Contains(exts, path.Ext(p)) {
				return nil
			}
			body, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			if path.Ext(p) == ".go" {
				body = goStrings(body)
			}
			b.Write(body)
			b.WriteByte('\n')
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	read(".", ".html", ".js")
	read("..", ".go")
	return b.String()
}

// goStrings returns the string literals of a Go source file, one a line.
func goStrings(src []byte) []byte {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	var out []byte
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok == token.STRING {
			out = append(append(out, lit...), '\n')
		}
	}
}

// builtNames are the prefixes of classes made at run time, so no file holds
// the whole name, each with where it is made. A name with one of these
// prefixes is not checked, so a variant under it that nothing makes any more
// is not found.
var builtNames = map[string]string{
	"empty--":        "templates/components.html, the empty state's thing",
	"gauge--":        "templates/server.html, the CPU and memory level",
	"lamp--":         "templates/layout.html, the top bar's server state",
	"message--":      "templates/components.html, the message's kind",
	"plate__state--": "templates/server.html, the server state on its plate",
	"state--":        "templates/layout.html (server state) and templates/apitokens.html (token and access state)",
	"state-plate--":  "templates/apitokens.html, MCP and API access on or off",
	"status-card--":  "templates/design.html, the server state on the component page",
	"step-state--":   "serverpage.go, stepStateClass",
	"toast--":        "templates/toast.html, success or error",
}

// Every class and id the stylesheet names is used by a template, a script or
// the Go code (#1017): a rule for a name nothing uses styles nothing.
func TestStylesheetHasNoDeadSelectors(t *testing.T) {
	rules := stylesheetRules(t)
	// The factory map's sheet and the log lines' sheet (linked inside the log
	// box's shadow root) are held to the same rule (#1410).
	for _, f := range []string{"factorymap.css", "log.css"} {
		body, err := staticFS.ReadFile("static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, parseCSS(f, string(body))...)
	}
	src := webSources(t)
	for _, d := range deadSelectorNames(rules, src, builtNames) {
		t.Errorf("%s: no template, script or Go file uses this name; delete the rule, or list its prefix in builtNames if it is made at run time", d)
	}
	for _, d := range deadCustomProperties(rules, src) {
		t.Errorf("%s: nothing reads this custom property with var(); delete it", d)
	}
	for p, where := range builtNames {
		if !nameUsed(src, p) {
			t.Errorf("builtNames lists %q (%s), which no template, script or Go file makes any more; remove it", p, where)
		}
	}
}

// The dead-selector guard catches a class or id nothing uses, wherever the
// selector names it, and lets a used name, a longer used name's prefix, an
// attribute value and a built name pass.
func TestDeadSelectorGuardCatchesPlantedMistakes(t *testing.T) {
	rules := parseCSS("a.css", `@layer components {
.used, #used-id { color: red; }
.gone { color: red; }
.used:not(.also-gone) > [class~="not-a-name"] { color: red; }
#gone-id, .use { color: red; }
.kind--warm { color: red; }
.used::after { content: ".nope"; }
}`)
	src := `<p class="used kind--{{.Kind}}" id="used-id">`
	got := deadSelectorNames(rules, src, map[string]string{"kind--": "a test"})
	want := []string{"a.css:3 .gone", "a.css:4 .also-gone", "a.css:5 #gone-id", "a.css:5 .use"}
	if !slices.Equal(got, want) {
		t.Errorf("got dead names %q, want %q", got, want)
	}
}

// The guard catches a custom property nothing reads, and lets one a rule, an
// inline style or a script reads pass.
func TestDeadCustomPropertyGuardCatchesPlantedMistakes(t *testing.T) {
	rules := parseCSS("a.css", `:root { --used: 1px; --gone: 2px; --inline: red; --scripted: 0; }
.x { margin: var(--used); --also-gone: var(--used); }`)
	src := `<p style="color: var(--inline)"></p><script>s.getPropertyValue("--scripted")</script>`
	got := deadCustomProperties(rules, src)
	want := []string{"a.css:1 --gone", "a.css:2 --also-gone"}
	if !slices.Equal(got, want) {
		t.Errorf("got dead properties %q, want %q", got, want)
	}
}

// Only a Go file's string literals count as markup, not its comments or
// identifiers.
func TestGoStringsKeepsOnlyStringLiterals(t *testing.T) {
	got := string(goStrings([]byte("package p\n\n// a .comment class\nvar hint = `<p class=\"raw\">` + \"<b class='quoted'>\"\n")))
	want := "`<p class=\"raw\">`\n\"<b class='quoted'>\"\n"
	if got != want {
		t.Errorf("goStrings = %q, want %q", got, want)
	}
}

// rtlFree is a selector without its right-to-left condition, spaces squashed.
func rtlFree(sel string) string {
	for _, c := range []string{":dir(rtl)", `[dir="rtl"]`, "[dir=rtl]"} {
		sel = strings.ReplaceAll(sel, c, "")
	}
	return strings.Join(strings.Fields(sel), " ")
}

// cssDecl is the value rule r gives property name, or "".
func cssDecl(r cssRule, name string) string {
	for _, d := range r.decls {
		if d.Name == name {
			return d.Value
		}
	}
	return ""
}

// cssTurn reads the degrees of a transform that is one rotate(), or false.
func cssTurn(v string) (float64, bool) {
	var deg float64
	_, err := fmt.Sscanf(v, "rotate(%gdeg)", &deg)
	return deg, err == nil
}

// The chevron is drawn pointing to the right. Where it points the way the
// text runs (a breadcrumb, a link on), right-to-left text needs it mirrored,
// so each such rule has a right-to-left twin that mirrors it. A foldout's
// chevron points down and turns to point up, and it passes the line's end
// on the way, under either direction (#1410; no right-to-left language ships,
// so this unit check stands in for an end-to-end one).
func TestChevronsFollowTheTextDirection(t *testing.T) {
	rules := stylesheetRules(t)
	mirrored := map[string]bool{}
	for _, r := range rules {
		if !strings.Contains(cssDecl(r, "transform"), "scaleX(-1)") {
			continue
		}
		for _, sel := range r.selectors {
			if rtlFree(sel) != strings.Join(strings.Fields(sel), " ") {
				mirrored[rtlFree(sel)] = true
			}
		}
	}
	turns := map[string]float64{}
	for _, r := range rules {
		chevron := strings.Contains(cssDecl(r, "mask"), "--i-chevron")
		turn, turned := cssTurn(cssDecl(r, "transform"))
		for _, sel := range r.selectors {
			switch {
			case chevron && !turned && !mirrored[rtlFree(sel)]:
				t.Errorf("%s:%d %s: the chevron points right under right-to-left text too; mirror it under :dir(rtl)", r.file, r.line, sel)
			case turned && strings.HasSuffix(sel, "> summary::after") && strings.Contains(sel, ".plan-panel__list"):
				key := "closed"
				if strings.Contains(sel, "[open]") {
					key = "open"
				}
				if strings.Contains(sel, ":dir(rtl)") {
					key += " rtl"
				}
				turns[key] = turn
			}
		}
	}
	end := func(from, to float64) float64 { return math.Mod(math.Mod((from+to)/2, 360)+360, 360) }
	if len(turns) != 3 {
		t.Fatalf("read the foldout chevron's turns %v; want closed, open and open rtl", turns)
	}
	if got := end(turns["closed"], turns["open"]); got != 0 {
		t.Errorf("left to right, the foldout chevron turns through %g degrees, not the line's end (0)", got)
	}
	if got := end(turns["closed"], turns["open rtl"]); got != 180 {
		t.Errorf("right to left, the foldout chevron turns through %g degrees, not the line's end (180)", got)
	}
}

// The factory map's layer colours have one home, categoryColors in
// internal/factorymap: the legend's swatch takes its fill from Category.Hex
// and the factory map's sheet writes no colour of its own (#1410).
func TestFactoryMapLayerColoursHaveOneHome(t *testing.T) {
	body, err := staticFS.ReadFile("static/factorymap.css")
	if err != nil {
		t.Fatal(err)
	}
	hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	for _, r := range parseCSS("factorymap.css", string(body)) {
		for _, d := range r.decls {
			if hex.MatchString(d.Value) {
				t.Errorf("factorymap.css:%d %s: %s writes a colour; a layer's colour comes from categories.go, any other from a token", r.line, strings.Join(r.selectors, ", "), d.Value)
			}
		}
	}
	page, err := templateFS.ReadFile("templates/factorymap.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `class="factorymap__swatch" style="background: {{.Hex}}"`) {
		t.Error("the legend's swatch does not take its fill from Category.Hex")
	}
}
