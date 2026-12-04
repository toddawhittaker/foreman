package world

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// SPEC 5.14, 6.1, 6.8: a folder mod may hold its own files whose names
// look like Foreman's work in progress. Only the places Foreman puts its
// work are treated as such, so these survive a snapshot round trip and
// startup recovery, while a genuine interrupted operation is still cleared.
func TestModFilesThatLookLikeLeftoversSurvive(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	resources := []string{
		"mods/folder-mod/.staging-graphics/icon.png",
		"mods/folder-mod/.partial-data.lua",
		"mods/folder-mod/locale/.deleting-en.cfg",
	}
	for _, p := range resources {
		write(t, filepath.Join(dir, filepath.FromSlash(p)), "mod resource", t0)
	}
	interrupted := []string{
		filepath.Join(dir, ModsDir, PrefixPartial+"abcd"),
		filepath.Join(dir, SavesDir, PrefixPartial+"ef01"),
		filepath.Join(dir, PrefixPartial+"0123"),
		filepath.Join(m.dirs.Worlds, PrefixStaging+"new-1234", "world.json"),
		filepath.Join(m.dirs.Snapshots, id, PrefixPartial+"5678", "snapshot.json"),
	}
	for _, p := range interrupted {
		write(t, p, "x", t0)
	}

	snap, err := m.TakeSnapshot(id, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range snap.Files {
		got = append(got, f.Path)
	}
	for _, p := range resources {
		if !slices.Contains(got, p) {
			t.Errorf("snapshot left out %s", p)
		}
	}
	for _, p := range got {
		if filepath.Base(p) == PrefixPartial+"abcd" || filepath.Base(p) == PrefixPartial+"ef01" || p == PrefixPartial+"0123" {
			t.Errorf("snapshot holds Foreman's work in progress %s", p)
		}
	}

	if err := m.Recover(slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	for _, p := range resources {
		if !exists(filepath.Join(dir, filepath.FromSlash(p))) {
			t.Errorf("recovery removed the mod's own %s", p)
		}
		if !exists(filepath.Join(m.dirs.Snapshots, id, snap.Name, filepath.FromSlash(p))) {
			t.Errorf("recovery removed %s from the snapshot", p)
		}
	}
	for _, p := range interrupted {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("recovery left %s", p)
		}
	}

	// The snapshot restores the mod whole.
	if err := os.RemoveAll(filepath.Join(dir, ModsDir, "folder-mod")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore(context.Background(), id, snap.Name, "test"); err != nil {
		t.Fatal(err)
	}
	for _, p := range resources {
		if !exists(filepath.Join(dir, filepath.FromSlash(p))) {
			t.Errorf("restore lost %s", p)
		}
	}
}
