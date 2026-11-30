package web

import (
	"cmp"
	"net/url"
	"strings"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// VersionPicker fills the game version select's options
// (SPEC 10.7). Above, when set, leaves out versions not newer than it.
// Selected, when it is one of the listed versions, is the option chosen.
type VersionPicker struct {
	Above, Selected      string
	Versions             []string
	Stable, Experimental string
	Unreachable          bool
}

// ReleaseNotice says whether a newer Factorio release is out (SPEC 10.2).
// Stable and Experimental are set only when newer than Current. An empty
// UpdatePath means the newer release has no image yet, so Update is off.
type ReleaseNotice struct {
	Current, Stable, Experimental, UpdatePath, ChangelogURL string
	Unreachable                                             bool
}

// UpdatePage confirms moving the active world to a newer game version
// (SPEC 10.3).
type UpdatePage struct {
	World        world.Summary
	Target       string
	VersionError i18n.Msg
	Running      bool
	CountdownForm
	Refusal i18n.Msg
}

// Will is the confirm page's list of what the update does, which the
// update_game_version preview gives too (SPEC 10.3, 21.8).
func (p UpdatePage) Will() []i18n.Msg {
	will := []i18n.Msg{i18n.M("server.update.download")}
	if p.Running {
		will = append(will, i18n.M("server.update.warn"))
	}
	will = append(will, i18n.M("server.update.snapshot", "world", p.World.Name, "label", i18n.M("worlds.snapshot.label.before_update")), i18n.M("server.update.set"))
	if p.Running {
		will = append(will, i18n.M("server.update.start"))
	} else {
		will = append(will, i18n.M("server.anyway.leave_stopped"))
	}
	return append(will, i18n.M("server.update.undo"))
}

// RollbackPage confirms going back to the version before the last update
// (SPEC 10.4).
type RollbackPage struct {
	World    world.Summary
	Snapshot world.Snapshot
	Version  string
	Running  bool
	CountdownForm
	Error i18n.Msg
	// Return is the page the rollback was begun on, which a rollback that
	// ends at once and Cancel go back to (SPEC 10.4).
	Return string
}

// Will is the confirm page's list of what the rollback does, which the
// rollback_game_version preview gives too (SPEC 10.4, 21.8).
func (p RollbackPage) Will() []i18n.Msg {
	var will []i18n.Msg
	if p.Running {
		will = append(will, i18n.M("server.update.warn"))
	}
	before := i18n.M("worlds.snapshot.label.before_restore")
	will = append(will, i18n.M("server.rollback.snapshot", "world", p.World.Name, "label", before),
		i18n.M("server.rollback.restore", "label", snapshotLabelArg(p.Snapshot), "time", momentUTC(p.Snapshot.TakenAt), "version", p.Version))
	if p.Running {
		will = append(will, i18n.M("server.rollback.start", "version", p.Version))
	}
	return append(will, i18n.M("server.rollback.undo", "label", before))
}

// RollbackOffer is what the world page shows to offer a rollback: the
// "Before update" snapshot and the version it goes back to (SPEC 10.4).
type RollbackOffer struct {
	Snapshot world.Snapshot
	Version  string
	Path     string
}

// versionsPath is where the picker's suggestion list loads from. A page that
// already names a version passes it as selected, so the list comes back with
// that one chosen.
func versionsPath(above, selected string) string {
	q := url.Values{}
	if above != "" {
		q.Set("above", above)
	}
	if selected != "" {
		q.Set("selected", selected)
	}
	if len(q) == 0 {
		return PathVersions
	}
	return PathVersions + "?" + q.Encode()
}

func (VersionPicker) templateName() string { return "versions" }
func (ReleaseNotice) templateName() string { return "versions" }
func (UpdatePage) templateName() string    { return "update" }
func (RollbackPage) templateName() string  { return "rollback" }
func (UpdatePage) navItem() string         { return PathWorlds }
func (RollbackPage) navItem() string       { return PathWorlds }

func (p UpdatePage) hasErrors() bool   { return len(p.Problems()) > 0 }
func (p RollbackPage) hasErrors() bool { return !p.CountdownError.IsZero() }

// Problems lists the field errors in the order the fields appear.
func (p UpdatePage) Problems() []Problem {
	return problems(Problem{"update-version", p.VersionError}, Problem{"countdown", p.CountdownError})
}

// Problems lists the countdown field's error.
func (p RollbackPage) Problems() []Problem {
	return problems(Problem{"countdown", p.CountdownError})
}

// Label marks the stable and experimental releases in the suggestion list.
func (p VersionPicker) Label(v string) i18n.Msg {
	switch v {
	case p.Stable:
		return i18n.M("server.versions.stable", "version", v)
	case p.Experimental:
		return i18n.M("server.versions.experimental", "version", v)
	}
	return i18n.M("server.versions.plain", "version", v)
}

// chosenVersion is the version a form asked for: the typed field wins
// over the select when it is filled.
func chosenVersion(picked, typed string) string {
	if t := strings.TrimSpace(typed); t != "" {
		return t
	}
	return strings.TrimSpace(picked)
}

// updateVersion is chosenVersion for the update form, which opens with its
// target in both fields. A box that still holds the target it was opened with
// was not edited, so a different pick in the dropdown is the admin's choice.
// opened is only compared, never used as a version.
func updateVersion(picked, typed, opened string) string {
	picked, typed, opened = strings.TrimSpace(picked), strings.TrimSpace(typed), strings.TrimSpace(opened)
	if opened != "" && typed == opened && picked != "" {
		return picked
	}
	return chosenVersion(picked, typed)
}

// Paths the pages link and post to.
func (p UpdatePage) Path() string      { return worldPath(p.World.ID) + "/update" }
func (p UpdatePage) WorldPath() string { return worldPath(p.World.ID) }
func (p UpdatePage) VersionsPath() string {
	return versionsPath(p.World.GameVersion, p.Target)
}
func (p RollbackPage) Path() string      { return withReturn(rollbackPath(p.World.ID), p.Return) }
func (p RollbackPage) WorldPath() string { return cmp.Or(p.Return, worldPath(p.World.ID)) }
func (p WorldPage) UpdatePath() string   { return worldPath(p.World.ID) + "/update" }
func (ImportForm) VersionsPath() string  { return versionsPath("", "") }
