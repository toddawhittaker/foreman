package world

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SPEC 5.1: a start changes the world (the mod list, the chosen save's
// time, the autosave tidy), so each of those steps refuses a world a newer
// Foreman wrote and writes nothing.
func TestStartStepsRefuseANewerWorld(t *testing.T) {
	m, _ := newTestManager(t)
	id, err := m.Create(context.Background(), "Future", "2.0.77", false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.Dirs().Worlds, id)
	old := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"base.zip", "_autosave3.zip", "_autosave7.zip"} {
		p := filepath.Join(dir, SavesDir, name)
		if err := os.WriteFile(p, []byte("save"), 0o600); err != nil { //nolint:gosec // a test temp folder
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetLoadSave(id, "base.zip"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, MetaFile)
	b, err := os.ReadFile(p) //nolint:gosec // a test temp folder
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), `"format_version": 1`, `"format_version": 2`, 1))
	if err := os.WriteFile(p, b, 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}

	if err := m.EnsureModList(id); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("EnsureModList: %v, want ErrNewerFormat", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ModsDir, ModListFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("mod-list.json was written (stat: %v)", err)
	}
	if _, err := m.PrepareLoad(id); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("PrepareLoad: %v, want ErrNewerFormat", err)
	}
	if _, _, err := m.PlanAutosaveTidyHeld(id, 2, ""); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("PlanAutosaveTidyHeld: %v, want ErrNewerFormat", err)
	}
	info, err := os.Stat(filepath.Join(dir, SavesDir, "base.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("the chosen save's time changed to %v", info.ModTime())
	}
}
