package web

import (
	"net/url"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/world"
)

// portalPath is a mod's page on the mod portal.
func portalPath(name string) string { return "https://mods.factorio.com/mod/" + url.PathEscape(name) }

// ModName is what the mod-name partial shows: a mod's title, or its name
// when it has none, linked to its portal page when Link is set.
type ModName struct {
	Name, Title string
	Link        bool
}

// IsName says the title shown is the mod's name, which never hyphenates.
func (m ModName) IsName() bool { return m.Title == m.Name }

// modName is the mod-name partial's input. title falls back to name; link
// is false for a folder mod or one the portal lacks, and a built-in mod is
// never linked (SPEC 9.15).
func modName(name, title string, link bool) ModName {
	if strings.TrimSpace(title) == "" {
		title = name
	}
	return ModName{Name: name, Title: title, Link: link && !builtinName(name)}
}

// builtinName says name is a built-in mod of any supported game line.
func builtinName(name string) bool {
	for _, l := range mapgen.Lines {
		if slices.Contains(world.BuiltinMods(l+".0"), name) {
			return true
		}
	}
	return false
}

// builtinTitle is a built-in mod's name in the reader's language, or zero
// for any other mod. The portal titles them "[reserved]", so the game's own
// names in each language stand in (SPEC 9.7, 22.3).
func builtinTitle(name string) i18n.Msg {
	switch name {
	case world.ModBase:
		return i18n.M("mods.builtin.base")
	case world.ModSpaceAge:
		return i18n.M("mods.builtin.space_age")
	case "quality":
		return i18n.M("mods.builtin.quality")
	case "elevated-rails":
		return i18n.M("mods.builtin.elevated_rails")
	case "recycler":
		return i18n.M("mods.builtin.recycler")
	}
	return i18n.Msg{}
}

// modArg is a mod as a message argument: a built-in mod by the game's name
// for it, any other by title, a mod's own words a page translator leaves be.
func modArg(name, title string) any {
	if m := builtinTitle(name); !m.IsZero() {
		return m
	}
	if strings.TrimSpace(title) == "" {
		title = name
	}
	return i18n.Ident(title)
}
