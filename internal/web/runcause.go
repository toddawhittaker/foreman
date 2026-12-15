package web

import (
	"cmp"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// runCause is why a one-off game run failed (the map preview, resource
// count, territories, real-game picture, planets and mod settings runs), as
// the game's output gives it, read the way a failed start is (SPEC 5.6, 8.7,
// 9.6). Mod and Other are the world's own mods the output names; a name the
// world does not have is never shown, as the output is untrusted text a
// mod's code can shape (SPEC 14.1, 14.6).
type runCause struct {
	// Kind is the catalogue's reason, "" when unknown.
	Kind string
	// Mod is the mod whose error stopped the game, or for a clash the mod
	// that removed what another needs or that declares Other incompatible;
	// nil when the output names none of the world's own mods.
	Mod *world.InstalledMod
	// Other is the second mod of a clash, when the output names it and the
	// world has it, built in or not.
	Other *world.InstalledMod
	// OtherNamed says the output names a second mod of a clash, whether or
	// not the world has it: then Mod declares another mod incompatible,
	// rather than removing what another needs.
	OtherNamed bool
	// Said is the game's error line, masked and cut by the game package
	// (SPEC 14.8); the templates escape it.
	Said string
}

// readRunCause reads err's failed run against the world's installed mods,
// matched as game.WorldCrashMods matches them; ok is false when err is not
// a run the game failed, out of memory included, so the caller keeps its
// own words.
func readRunCause(installed []world.InstalledMod, err error) (c runCause, ok bool) {
	// One-off runs get none of the world's server settings or its RCON
	// password, so there is no secret of the world for the game to print;
	// RunFailureReason still masks a printed secret command (SPEC 14.8).
	r, ok := game.RunFailureReason(err)
	if !ok {
		return runCause{}, false
	}
	c = runCause{Kind: r.Kind, Said: r.Said, OtherNamed: r.OtherMod != ""}
	c.Mod, c.Other = game.WorldCrashMods(r, installed)
	if c.Mod == nil && (r.Kind == crashreasons.ModError || r.Kind == "") {
		// An error in a mod's event, or one the catalogue does not know,
		// may still name its mod on the event line or by a path into its
		// files.
		c.Mod = crashedWorldMod(installed, err)
	}
	return c, true
}

// modTitle is how a page names an installed mod: its title, else its name.
func modTitle(m *world.InstalledMod) i18n.Fragment { return i18n.Ident(cmp.Or(m.Title, m.Name)) }

// msg words the cause after the surface's own sentence, with the world's
// Mods tab linked when a mod is named. The named mod is what the game
// reported, which a mod's own output could imitate, so it is worded as the
// game's report. When no mod is named, the catalogue's plain words, if
// any, come before Factorio's own line. It is zero when there is nothing
// to say.
func (c runCause) msg(id string) i18n.Msg {
	if c.Mod != nil {
		mods := i18n.LinkMsg{Href: modsPath(id), Text: i18n.M("server.run.mods_tab")}
		switch {
		case c.Kind == crashreasons.ModConflict && c.Other != nil:
			return i18n.M("server.run.mod_conflict_with", "mod", modTitle(c.Mod), "other", modTitle(c.Other), "mods", mods)
		case c.Kind == crashreasons.ModConflict && c.OtherNamed:
			return i18n.M("server.run.mod_conflict_other", "mod", modTitle(c.Mod), "mods", mods)
		case c.Kind == crashreasons.ModConflict:
			return i18n.M("server.run.mod_conflict", "mod", modTitle(c.Mod), "mods", mods)
		}
		return i18n.M("server.run.mod_error", "mod", modTitle(c.Mod), "mods", mods)
	}
	// The plain words never name a mod: no mod the output names is the
	// world's.
	kind := crashCause(game.LoadReason{Kind: c.Kind}, nil)
	said := c.said()
	switch {
	case kind.IsZero():
		return said
	case said.IsZero():
		return kind
	}
	return join(kind, said)
}

// said is "Factorio said: <line>.", or zero when the game said nothing.
func (c runCause) said() i18n.Msg {
	if c.Said == "" {
		return i18n.Msg{}
	}
	return i18n.M("server.run.said", "said", i18n.Game(strings.TrimSuffix(c.Said, ".")))
}

// runLogAttrs are the game's reason and error line for Foreman's log, so
// the log holds the cause even when the page names it (SPEC 5.6, 9.6); the
// line is masked and cut by the game package (SPEC 14.8). Empty when err is
// not a run the game failed.
func runLogAttrs(err error) []any {
	r, ok := game.RunFailureReason(err)
	if !ok {
		return nil
	}
	return []any{"reason", r.Kind, "said", r.Said}
}

// runFailureMsg is lead, the surface's own sentence for a failed run,
// followed by the game's cause when err is a run the game failed and its
// output gave one; ok is false otherwise, and msg is lead.
func runFailureMsg(lead i18n.Msg, id string, installed []world.InstalledMod, err error) (msg i18n.Msg, ok bool) {
	c, ok := readRunCause(installed, err)
	if !ok {
		return lead, false
	}
	if cause := c.msg(id); !cause.IsZero() {
		return join(lead, cause), true
	}
	return lead, true
}
