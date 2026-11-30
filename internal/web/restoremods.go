package web

import (
	"bytes"
	"maps"
	"slices"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Undoing a mod change restores its "Before mod change" snapshot; the
// confirmation says what that does to the mods, in the admin's words
// (SPEC 9.4, 17.5), from the mods folders of the snapshot and the world.

// modEnabled says whether the game runs the mod: one mod-list.json does not
// turn off is on.
func modEnabled(st world.ModFolder, name string) bool {
	on, ok := st.Listed[name]
	return !ok || on
}

// modUndoSteps says what restoring the snapshot from was does to the mods
// of now: the mods it removes, puts back, returns to their old version or
// turns back on or off, and the mod settings it puts back.
func modUndoSteps(was, now world.ModFolder) []i18n.Msg {
	var remove, putBack, on, off []i18n.Msg
	var versions []i18n.Msg
	for _, name := range slices.Sorted(maps.Keys(now.Zips)) {
		if _, ok := was.Zips[name]; !ok {
			remove = append(remove, modItem(name, now.Zips[name]))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(was.Zips)) {
		v, ok := now.Zips[name]
		switch {
		case !ok:
			putBack = append(putBack, modItem(name, was.Zips[name]))
		case v != was.Zips[name]:
			versions = append(versions, i18n.M("server.restore.mods.version", "mod", i18n.Ident(name), "version", was.Zips[name]))
		}
	}
	// A mod's on or off state is compared where both folders say it: a zip
	// in both, or a built-in mod both mod lists name. Without a list the
	// built-in mods follow the world's settings, not the list.
	var toggled []string
	for name := range was.Zips {
		if _, ok := now.Zips[name]; ok {
			toggled = append(toggled, name)
		}
	}
	if was.Listed != nil && now.Listed != nil {
		for name := range was.Listed {
			_, inNow := now.Listed[name]
			_, zip := was.Zips[name]
			if inNow && !zip {
				toggled = append(toggled, name)
			}
		}
	}
	slices.Sort(toggled)
	for _, name := range toggled {
		switch a, b := modEnabled(was, name), modEnabled(now, name); {
		case a && !b:
			on = append(on, i18n.M("server.list.names", "names", i18n.Ident(name)))
		case !a && b:
			off = append(off, i18n.M("server.list.names", "names", i18n.Ident(name)))
		}
	}
	var out []i18n.Msg
	if len(remove) > 0 {
		out = append(out, i18n.M("server.restore.mods.remove", "mods", andNames(remove)))
	}
	if len(putBack) > 0 {
		out = append(out, i18n.M("server.restore.mods.put_back", "mods", andNames(putBack)))
	}
	out = append(out, versions...)
	if len(on) > 0 {
		out = append(out, i18n.M("server.restore.mods.on", "mods", andNames(on)))
	}
	if len(off) > 0 {
		out = append(out, i18n.M("server.restore.mods.off", "mods", andNames(off)))
	}
	if was.HasSettings != now.HasSettings || !bytes.Equal(was.Settings, now.Settings) {
		out = append(out, i18n.M("server.restore.mods.settings"))
	}
	return out
}

func modItem(name, version string) i18n.Msg {
	return i18n.M("server.restore.mods.item", "mod", i18n.Ident(name), "version", version)
}

// andNames lists items as "a, b and c".
func andNames(items []i18n.Msg) i18n.Msg {
	if len(items) == 1 {
		return items[0]
	}
	return andList([]i18n.Msg{listMsg(items[:len(items)-1]), items[len(items)-1]})
}

// modUndo is what restoring the world's "Before mod change" snapshot does
// to its mods, or nil when the snapshot is another kind, a folder cannot be
// read, or the mods are the same; the page then reads as any restore.
func (s *server) modUndo(id string, snap world.Snapshot) []i18n.Msg {
	if snap.Reason != world.ReasonMods {
		return nil
	}
	was, err := s.worlds.SnapshotModFolder(id, snap.Name)
	if err != nil {
		s.log.Warn("read the snapshot's mods", "world", id, "error", err)
		return nil
	}
	now, err := s.worlds.WorldModFolder(id)
	if err != nil {
		s.log.Warn("read the world's mods", "world", id, "error", err)
		return nil
	}
	return modUndoSteps(was, now)
}
