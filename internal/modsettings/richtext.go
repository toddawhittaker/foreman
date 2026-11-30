package modsettings

import (
	"encoding/json"
	"html"
	"html/template"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/mapgen"
)

// Labeller resolves a localised name from the sections, as ResolveLocalised
// does, then strips its rich text and cuts it as StripRichText does. A name
// that does not resolve, or is empty once stripped, gives false, so the
// caller shows the name itself.
func Labeller(sections ...LocaleSections) mapgen.Labeller {
	return func(loc json.RawMessage) (string, bool) {
		s, ok := ResolveLocalised(loc, sections...)
		if !ok {
			return "", false
		}
		s = StripRichText(s)
		return s, s != ""
	}
}

// MaxLabelChars is the longest label, in characters, Foreman shows for a name
// a mod supplies, such as a planet or autoplace control (SPEC 14.6).
const MaxLabelChars = 100

// richTextRE matches one game rich-text tag: [entity=iron-ore], [img=a/b],
// [color=red], [/color], [font=default-bold] and the like.
var richTextRE = regexp.MustCompile(`\[/?[a-zA-Z][a-zA-Z0-9_-]*(?:=[^\[\]]*)?\]`)

// dropInvisible removes Unicode format characters (direction overrides,
// zero-width characters, the byte order mark) and control characters, which
// can reorder or hide text. White space is kept for Fields to collapse.
func dropInvisible(r rune) rune {
	if !unicode.IsSpace(r) && (unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Cc, r)) {
		return -1
	}
	return r
}

// StripRichText removes the game's rich-text tags from a resolved localised
// string, keeps the text between them, removes invisible and control
// characters (SPEC 14.6), collapses runs of white space and cuts the result
// to MaxLabelChars characters. Apply it after ResolveLocalised.
func StripRichText(s string) string {
	s = strings.Map(dropInvisible, s)
	s = strings.Join(strings.Fields(richTextRE.ReplaceAllString(s, " ")), " ")
	if r := []rune(s); len(r) > MaxLabelChars {
		s = strings.TrimSpace(string(r[:MaxLabelChars]))
	}
	return s
}

// RichTextIcons is the screen-reader text for the icons rich text may show,
// in the page's language.
type RichTextIcons struct {
	Warning, Info string
}

// richTagRE matches one rich-text tag at the start of the input.
var richTagRE = regexp.MustCompile(`^\[(/?)([a-zA-Z][a-zA-Z0-9_-]*)(?:=([^\[\]]*))?\]`)

// macroRE matches a locale macro: __CONTROL__toggle-driving__, __1__. The
// argument stops at the first "__", so a modifier form such as
// __ALT_CONTROL__1__toggle-driving__ is read in two steps (see parseMacro).
var macroRE = regexp.MustCompile(`^__(?:([A-Z][A-Z_]*?)__([a-zA-Z0-9_-]+?)|[0-9]+)__`)

// macroNameRE matches the action name that follows a modifier's number.
var macroNameRE = regexp.MustCompile(`^([a-zA-Z0-9_-]+?)__`)

// parseMacro reads a locale macro at the start of s. It returns the
// macro's text length, its kind (CONTROL, PLANET, ...) and its name; both
// are empty for a numbered placeholder such as __1__.
func parseMacro(s string) (n int, kind, name string, ok bool) {
	m := macroRE.FindStringSubmatch(s)
	if m == nil {
		return 0, "", "", false
	}
	n, kind, name = len(m[0]), m[1], m[2]
	// __ALT_CONTROL__1__toggle-driving__: a number, then the action.
	if name != "" && strings.Trim(name, "0123456789") == "" {
		if rest := macroNameRE.FindStringSubmatch(s[n:]); rest != nil {
			n, name = n+len(rest[0]), rest[1]
		}
	}
	return n, kind, name, true
}

// isControl reports whether a macro kind names a key binding's action:
// CONTROL, CONTROL_LEFT_CLICK, ALT_CONTROL and the like.
func isControl(kind string) bool {
	return kind == "CONTROL" || strings.HasPrefix(kind, "CONTROL_") || strings.HasSuffix(kind, "_CONTROL")
}

// fixedMacros are the macros the game writes with no action argument, in the
// order they are tried. A word is a key shown in a key span; an empty word is
// a styling marker that is dropped, leaving the text it wraps. The ALT forms
// carry a number, __ALT_CONTROL_LEFT_CLICK__1__, which is part of the macro.
var fixedMacros = []struct{ macro, word string }{
	{"__ALT_CONTROL_LEFT_CLICK__1__", "Left click"},
	{"__ALT_CONTROL_RIGHT_CLICK__1__", "Right click"},
	{"__CONTROL_LEFT_CLICK__", "Left click"},
	{"__CONTROL_RIGHT_CLICK__", "Right click"},
	{"__CONTROL_KEY_SHIFT__", "Shift"},
	{"__CONTROL_KEY_CTRL__", "Ctrl"},
	{"__CONTROL_STYLE_BEGIN__", ""},
	{"__CONTROL_STYLE_END__", ""},
	{"__REMARK_COLOR_BEGIN__", ""},
	{"__REMARK_COLOR_END__", ""},
}

// fixedMacro reads one of fixedMacros at the start of s, returning its text
// length and the key word to show.
func fixedMacro(s string) (n int, word string, ok bool) {
	for _, f := range fixedMacros {
		if strings.HasPrefix(s, f.macro) {
			return len(f.macro), f.word, true
		}
	}
	return 0, "", false
}

// objectTags are the tags that name a game object by its prototype name.
var objectTags = map[string]bool{
	"item": true, "fluid": true, "entity": true, "technology": true, "recipe": true,
	"planet": true, "space-location": true, "virtual-signal": true, "tile": true,
}

// richColors maps the game's named colours to Foreman's classes, each tied
// to a theme token that passes contrast in both themes. Other colours,
// including hex and r,g,b values, render as plain text.
var richColors = map[string]string{
	"red": "rt-danger", "orange": "rt-warn", "yellow": "rt-warn", "green": "rt-ok",
	"blue": "rt-info", "cyan": "rt-info", "purple": "rt-info", "pink": "rt-info",
	"gray": "rt-muted", "grey": "rt-muted",
}

// Readable makes a prototype or action name readable:
// space-science-pack becomes "Space science pack".
func Readable(name string) string {
	s := strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }), " ")
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// objectHTML is how an object tag ([item=space-science-pack]) shows: its
// name made readable, escaped. A valid prototype name also carries its wiki
// image file, which the page turns into an image when an admin has turned
// that on (SPEC 14.10). kind is the tag's name, or the kind of an [img] path;
// it also lets the page show the mod's own icon. Every object tag goes through
// here.
func objectHTML(kind, name string) string {
	// [item=iron-plate,quality=rare] names iron-plate; the rest is for the game.
	name, _, _ = strings.Cut(name, ",")
	text := html.EscapeString(Readable(name))
	if file, ok := WikiIconFile(name); ok {
		return objectMarker(file, kind, name, text)
	}
	return text
}

// iconHTML is how an [img=type/name] tag shows: Foreman's own icon for the
// game's warning and info sprites, the object's name for type/name, else
// nothing.
func iconHTML(path string, icons RichTextIcons) string {
	// The game writes [img=item/iron-plate] and [img=item.iron-plate].
	i := strings.IndexAny(path, "/.")
	if i < 0 {
		return ""
	}
	kind, name := path[:i], path[i+1:]
	if name == "" || strings.ContainsAny(name, "/.") {
		return ""
	}
	if kind == "utility" {
		switch {
		case strings.Contains(name, "warning") || strings.Contains(name, "alert") || strings.Contains(name, "danger"):
			return `<span class="rt-icon rt-icon--warning" role="img" aria-label="` + html.EscapeString(icons.Warning) + `"></span>`
		case strings.Contains(name, "info"):
			return `<span class="rt-icon rt-icon--info" role="img" aria-label="` + html.EscapeString(icons.Info) + `"></span>`
		}
		return ""
	}
	return objectHTML(kind, name)
}

// RichTextHTML renders a resolved localised string from a mod as HTML,
// keeping a safe subset of the game's rich text (SPEC 14.6): bold fonts,
// named colours, object names, warning icons, key-binding actions and, when
// multiline, line breaks. The HTML is built from an allowed list; no text,
// attribute or class from the mod reaches it unescaped. Unknown tags,
// closing tags that match nothing and a lone [ stay as literal text.
func RichTextHTML(s string, multiline bool, icons RichTextIcons) template.HTML {
	s = strings.Map(dropInvisible, s)
	var b strings.Builder
	var open []string // closing HTML for each open [color] or [font], "" when text only
	var tags []string // the tag name for each entry in open
	for len(s) > 0 {
		switch {
		case s[0] == '[':
			if m := richTagRE.FindStringSubmatch(s); m != nil && richTag(&b, m, &open, &tags, icons) {
				s = s[len(m[0]):]
				continue
			}
		case strings.HasPrefix(s, `\n`) || s[0] == '\n':
			if multiline {
				b.WriteString("<br>")
			} else {
				b.WriteByte(' ')
			}
			if s[0] == '\\' {
				s = s[2:]
			} else {
				s = s[1:]
			}
			continue
		case strings.HasPrefix(s, "__"):
			if n, word, ok := fixedMacro(s); ok {
				if word != "" {
					b.WriteString(`<span class="rt-key">` + word + "</span>")
				}
				s = s[n:]
				continue
			}
			if n, kind, name, ok := parseMacro(s); ok {
				switch {
				case isControl(kind):
					// An action's name, not a key: the player may have rebound it.
					b.WriteString(`<span class="rt-key">` + html.EscapeString(Readable(name)) + "</span>")
				case name != "":
					b.WriteString(html.EscapeString(Readable(name)))
				}
				s = s[n:]
				continue
			}
		}
		_, n := utf8.DecodeRuneInString(s)
		b.WriteString(html.EscapeString(s[:n]))
		s = s[n:]
	}
	for i := len(open) - 1; i >= 0; i-- {
		b.WriteString(open[i])
	}
	return template.HTML(b.String()) //nolint:gosec // built from escaped text and fixed markup only
}

// richTag writes one matched tag and reports whether it was on the allowed
// list; a tag that is not stays as literal text.
func richTag(b *strings.Builder, m []string, open, tags *[]string, icons RichTextIcons) bool {
	closing, name, value := m[1] == "/", strings.ToLower(m[2]), m[3]
	hasValue := strings.Contains(m[0], "=")
	if closing {
		if hasValue || len(*tags) == 0 || (*tags)[len(*tags)-1] != name {
			return false
		}
		b.WriteString((*open)[len(*open)-1])
		*open, *tags = (*open)[:len(*open)-1], (*tags)[:len(*tags)-1]
		return true
	}
	switch {
	case name == "color" && hasValue:
		end := ""
		if class, ok := richColors[strings.ToLower(strings.TrimSpace(value))]; ok {
			b.WriteString(`<span class="` + class + `">`)
			end = "</span>"
		}
		*open, *tags = append(*open, end), append(*tags, name)
	case name == "font" && hasValue:
		end := ""
		if f := strings.ToLower(value); f == "default-bold" || strings.HasPrefix(f, "heading-") || strings.HasSuffix(f, "-bold") {
			b.WriteString("<strong>")
			end = "</strong>"
		}
		*open, *tags = append(*open, end), append(*tags, name)
	case objectTags[name] && hasValue && value != "" && !strings.HasPrefix(value, ","):
		b.WriteString(objectHTML(name, value))
	case name == "img" && hasValue:
		b.WriteString(iconHTML(value, icons))
	case name == "space-age" && !hasValue:
		b.WriteString("Space Age")
	default:
		return false
	}
	return true
}
