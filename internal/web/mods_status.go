package web

import (
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// ModStatus is what the portal says about a world's mods: updates and
// mods players cannot get (SPEC 9.3). It loads after the tab: one
// summary line above the table, and each mod's news in its own row.
type ModStatus struct {
	World       world.Summary
	Unreachable bool
	Updates     []mods.Update
	Flags       []mods.Flag
	// Current counts the mods the portal has at their installed version.
	Current int
	// Changeable maps the mods that get Change version to their installed
	// version (SPEC 9.3).
	Changeable map[string]string
	// titles maps each installed mod to its title from info.json.
	titles map[string]string
}

// Title is an installed mod's title, or its name when it has none.
func (p ModStatus) Title(name string) string {
	if t := p.titles[name]; t != "" {
		return t
	}
	return name
}

func (ModStatus) templateName() string { return "mods" }

// UpdateAllPath is the plan that updates every mod with an update.
func (p ModStatus) UpdateAllPath() string { return kindPlanPath(p.World.ID, mods.KindUpdate, "") }
func (p ModStatus) Path() string          { return modsPath(p.World.ID) }

// UpdatePath is the plan for one mod's update.
func (p ModStatus) UpdatePath(name string) string {
	return kindPlanPath(p.World.ID, mods.KindUpdate, name)
}

// VersionPath is the plan page for one mod held at its installed version,
// where its version list offers every release on the world's line (SPEC 9.3).
func (p ModStatus) VersionPath(name, version string) string {
	q := url.Values{"kind": {string(mods.KindUpdate)}, "name": {name}, versionPrefix + name: {version}}
	return planPath(p.World.ID, q)
}

// Slot ids of a row's places the status fills.
func (ModStatus) UpdateSlot(name string) string  { return slotID("update", name) }
func (ModStatus) PortalSlot(name string) string  { return slotID("portal", name) }
func (ModStatus) NoteSlot(name string) string    { return slotID("note", name) }
func (ModStatus) VersionSlot(name string) string { return slotID("version", name) }

// Count counts the flags of one severity, for the summary line.
func (p ModStatus) Count(sev mods.Severity) int {
	n := 0
	for _, f := range p.Flags {
		if f.Severity == sev {
			n++
		}
	}
	return n
}

// StatusRow is what the status puts in one mod's row.
type StatusRow struct {
	Name string
	// UpdateTo is the version its Update button offers; "" for none.
	UpdateTo string
	// Installed is the version Change version holds the mod at; "" when
	// the portal has no other release to change to.
	Installed   string
	Flags       []mods.Flag
	NotOnPortal bool
}

// Rows gathers the updates and flags by mod. A mod whose installed
// version is gone gets its fix, the update, even when that release is not
// newer than the installed one.
func (p ModStatus) Rows() []StatusRow {
	var out []StatusRow
	at := map[string]int{}
	row := func(name string) *StatusRow {
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, StatusRow{Name: name})
		}
		return &out[i]
	}
	for _, u := range p.Updates {
		row(u.Name).UpdateTo = u.To
	}
	for _, f := range p.Flags {
		r := row(f.Name)
		r.Flags = append(r.Flags, f)
		switch {
		case f.Code == mods.FlagNotOnPortal:
			r.NotOnPortal = true
		case f.Code == mods.FlagVersionGone && f.Update != "" && r.UpdateTo == "":
			r.UpdateTo = f.Update
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Changeable)) {
		row(name).Installed = p.Changeable[name]
	}
	return out
}

// FlagText words one flag in its mod's row, so it need not name the mod
// (SPEC 9.3).
func (ModStatus) FlagText(f mods.Flag) i18n.Msg {
	switch f.Code {
	case mods.FlagVersionGone:
		if f.Update == "" {
			return i18n.M("mods.row.gone_none", "version", f.Version)
		}
		return i18n.M("mods.row.gone", "version", f.Version)
	case mods.FlagDeprecated:
		return i18n.M("mods.row.deprecated")
	}
	return i18n.M("mods.row.not_on_portal")
}

// FlagClass is the kind of a flag, which colours its leading word.
func (ModStatus) FlagClass(f mods.Flag) string {
	switch f.Severity {
	case mods.SevError:
		return "mod-flag--error"
	case mods.SevWarning:
		return "mod-flag--warning"
	}
	return "mod-flag--note"
}

// FlagWord is the leading word of a flag (DESIGN 7.3).
func (ModStatus) FlagWord(f mods.Flag) i18n.Msg {
	switch f.Severity {
	case mods.SevError:
		return i18n.M("common.error.label")
	case mods.SevWarning:
		return i18n.M("common.label.warning")
	}
	return i18n.M("common.label.note")
}

// handleModStatus asks the portal for updates and availability. A portal
// that cannot be reached is said once, never read as "no updates".
func (s *server) handleModStatus(w http.ResponseWriter, r *http.Request, u store.User) {
	sum, ok := s.modsWorld(w, r, u)
	if !ok {
		return
	}
	ps, err := s.planner.Status(r.Context(), sum.ID)
	st := ModStatus{World: sum, Updates: ps.Updates, Flags: ps.Flags, Changeable: ps.Changeable}
	if err != nil {
		s.portalTrouble("check the mods on the portal", sum.ID, err)
		st = ModStatus{World: sum, Unreachable: true}
	}
	if !st.Unreachable {
		st.Current = currentCount(ps.Installed, st.Flags)
		st.titles = map[string]string{}
		for _, m := range ps.Installed {
			st.titles[m.Name] = m.Title
		}
	}
	s.fragment(w, r, st, "mod-status")
}

// currentCount counts the enabled portal mods the portal has at their
// installed version: not those it lacks, nor those whose version is gone.
func currentCount(list []world.InstalledMod, flags []mods.Flag) int {
	missing := map[string]bool{}
	for _, f := range flags {
		if f.Code == mods.FlagNotOnPortal || f.Code == mods.FlagVersionGone {
			missing[f.Name] = true
		}
	}
	n := 0
	for _, m := range list {
		if m.Enabled && !m.BuiltIn && !m.Local && !missing[m.Name] {
			n++
		}
	}
	return n
}
