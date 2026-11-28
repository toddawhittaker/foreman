package i18n

import (
	"html/template"
	"strings"
)

// Size is a number of bytes as a Msg argument. It is shown in the
// language's units, like Locale.Bytes.
type Size uint64

// Moment is a <time> element for a placeholder of HTML, so a sentence can
// hold a time that the page's script shows in the browser's zone. iso is
// the datetime attribute and text what shows without script (SPEC 17.11).
func Moment(iso, text string) Fragment {
	esc := template.HTMLEscapeString
	return Fragment{`<time datetime="` + esc(iso) + `">` + esc(text) + `</time>`, text}
}

// Day is Moment for a date alone, which the browser shows as a date in the
// viewer's zone (SPEC 17.11).
func Day(iso, text string) Fragment {
	esc := template.HTMLEscapeString
	return Fragment{`<time datetime="` + esc(iso) + `" data-day>` + esc(text) + `</time>`, text}
}

// NoWrap keeps text, such as a size, on one line.
func NoWrap(text string) Fragment {
	return Fragment{`<span class="nowrap">` + template.HTMLEscapeString(text) + `</span>`, text}
}

// Strong emphasises text, such as a name the person must type.
func Strong(text string) Fragment {
	return Fragment{"<strong>" + template.HTMLEscapeString(text) + "</strong>", text}
}

// Codes is a run of code elements, joined by the language's list
// separator, for a placeholder of HTML, such as a list of version numbers.
func (l Locale) Codes(items []string) Fragment {
	sep := l.T("common.list.sep")
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = Code(it).html
	}
	return Fragment{strings.Join(parts, template.HTMLEscapeString(sep)), strings.Join(items, sep)}
}

// Ident is a name a program reads, such as a mod's: it never breaks with a
// hyphen, and a page translator leaves it as it is.
func Ident(s string) Fragment {
	return Fragment{`<span class="ident" translate="no">` + template.HTMLEscapeString(s) + `</span>`, s}
}

// Idents is a run of Idents, joined by the language's list separator.
func (l Locale) Idents(items []string) Fragment {
	sep := l.T("common.list.sep")
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = Ident(it).html
	}
	return Fragment{strings.Join(parts, template.HTMLEscapeString(sep)), strings.Join(items, sep)}
}

// ExternalLink is a link to an address on another site, such as
// factorio.com, whose text is linkKey's translation. It opens in a new tab
// and says so to a screen reader. Callers pass fixed https addresses.
func (l Locale) ExternalLink(href, linkKey string) Fragment {
	esc := template.HTMLEscapeString
	text := l.T(linkKey)
	return Fragment{`<a href="` + esc(href) + `" target="_blank" rel="noopener noreferrer">` + esc(text) +
		`<span class="visually-hidden"> ` + esc(l.T("common.link.new_tab")) + `</span></a>`, text}
}

// Anchor is a link to a place on the same page, such as another mod's
// group, whose text is a name the program reads and so is never translated.
// Only a "#" followed by a plain id is accepted; anything else shows the
// name without a link.
func Anchor(id, name string) Fragment {
	if !validAnchorID(id) {
		return Ident(name)
	}
	return Fragment{`<a href="#` + id + `" class="mod-title ident" translate="no">` + template.HTMLEscapeString(name) + `</a>`, name}
}

func validAnchorID(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(r rune) bool {
		isPlain := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		return !isPlain
	})
}
