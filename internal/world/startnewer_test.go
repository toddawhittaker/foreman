package world

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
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

// SPEC 5.1: startup recovery never changes a world a newer Foreman wrote,
// so its RCON password file keeps the mode it has, in the live world and in
// a snapshot that newer Foreman made. A supported world beside it is still
// narrowed (SPEC 14.8).
func TestRecoverLeavesANewerWorldsPasswordFile(t *testing.T) {
	m, _ := newTestManager(t)
	newer := []string{
		filepath.Join(m.dirs.Worlds, "future"),
		filepath.Join(m.dirs.Snapshots, "future", "20261103T142501Z"),
	}
	supported := filepath.Join(m.dirs.Worlds, "base")
	for _, dir := range append([]string{supported}, newer...) {
		if err := os.MkdirAll(filepath.Join(dir, ConfigDir), 0o750); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, RCONPasswordFile)
		if err := os.WriteFile(p, []byte("pw"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o644); err != nil { // #nosec G302 -- the wide mode under test
			t.Fatal(err)
		}
	}
	for _, dir := range newer {
		meta := `{"format_version": ` + strconv.Itoa(FormatVersion+1) + `, "name": "Future"}`
		if err := os.WriteFile(filepath.Join(dir, MetaFile), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Recover(slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	for _, dir := range newer {
		if got := mode(t, filepath.Join(dir, RCONPasswordFile)); got != 0o644 {
			t.Errorf("%s: newer world's password file has mode %v, want it left at 0644", dir, got)
		}
	}
	if got := mode(t, filepath.Join(supported, RCONPasswordFile)); got != 0o640 {
		t.Errorf("supported world's password file has mode %v, want 0640", got)
	}
}
