package world

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRCONPasswordCreatedOnceAndKept(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	p := filepath.Join(dir, RCONPasswordFile)

	first, err := m.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Reveal()) < 32 {
		t.Fatalf("password too short: %d characters", len(first.Reveal()))
	}
	if got := mode(t, p); got != 0o640 {
		t.Fatalf("mode %v, want 0640", got)
	}
	second, err := m.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	if second.Reveal() != first.Reveal() {
		t.Fatal("an existing password was replaced")
	}
	if s := fmt.Sprintf("%v %s %+v", first, first, first); s != "[redacted] [redacted] [redacted]" {
		t.Fatalf("the password printed as %q", s)
	}

	// Another world gets its own password.
	other, err := m.Create(t.Context(), "Other", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	third, err := m.RCONPassword(other)
	if err != nil {
		t.Fatal(err)
	}
	if third.Reveal() == first.Reveal() {
		t.Fatal("two worlds share a password")
	}
}

func TestRCONPasswordReadsExistingFile(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	writeFile(t, filepath.Join(dir, RCONPasswordFile), "  admin-chosen \n")
	pw, err := m.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	if pw.Reveal() != "admin-chosen" {
		t.Fatal("the existing password was not read as written")
	}
}

func TestRCONPasswordRefusesSymlinkAndEmpty(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	p := filepath.Join(dir, RCONPasswordFile)
	if err := os.Symlink("../world.json", p); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RCONPassword(id); err == nil {
		t.Fatal("a symlinked password file was read")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, "\n")
	if _, err := m.RCONPassword(id); err == nil {
		t.Fatal("an empty password was accepted")
	}
}

func TestRCONPasswordMakesMissingConfigFolder(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	if err := os.Remove(filepath.Join(dir, ConfigDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RCONPassword(id); err != nil {
		t.Fatal(err)
	}
}

// markNewer rewrites world.json with a format_version newer than this
// Foreman's, as a newer Foreman would leave it.
func markNewer(t *testing.T, dir string) {
	t.Helper()
	p := filepath.Join(dir, MetaFile)
	b, err := os.ReadFile(p) //nolint:gosec // a test's own temp folder
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	meta["format_version"] = FormatVersion + 1
	if b, err = json.Marshal(meta); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// putRCONPassword writes a password file with perm, and sets its folder's
// modification time to a fixed past moment, so any file made or removed in
// the folder afterwards shows.
func putRCONPassword(t *testing.T, dir string, perm os.FileMode) time.Time {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ConfigDir), 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, RCONPasswordFile)
	writeFile(t, p, "kept\n")
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, ConfigDir), at, at); err != nil {
		t.Fatal(err)
	}
	return at
}

func configDirTime(t *testing.T, dir string) time.Time {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, ConfigDir))
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

// A password file already there is only read: no temporary file is made
// beside it, so a re-attach changes nothing in the world (SPEC 5.1, 14.8).
func TestRCONPasswordExistingFileWritesNothing(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	at := putRCONPassword(t, dir, 0o640)
	pw, err := m.RCONPassword(id)
	if err != nil || pw.Reveal() != "kept" {
		t.Fatalf("RCONPassword = %v, %v; want the existing password", pw, err)
	}
	if got := configDirTime(t, dir); !got.Equal(at) {
		t.Errorf("the config folder changed at %v: a file was made or removed beside the password", got)
	}
}

// SPEC 5.1: a world a newer Foreman wrote is not changed. Its password is
// read as it is, with its mode left alone, and a missing one is not made.
func TestRCONPasswordOfANewerWorldWritesNothing(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	markNewer(t, dir)
	at := putRCONPassword(t, dir, 0o644)
	pw, err := m.RCONPassword(id)
	if err != nil || pw.Reveal() != "kept" {
		t.Fatalf("RCONPassword = %v, %v; want the existing password", pw, err)
	}
	if got := mode(t, filepath.Join(dir, RCONPasswordFile)); got != 0o644 {
		t.Errorf("mode %v, want it left at 0644", got)
	}
	if got := configDirTime(t, dir); !got.Equal(at) {
		t.Errorf("the config folder changed at %v", got)
	}

	if err := os.Remove(filepath.Join(dir, RCONPasswordFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RCONPassword(id); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("RCONPassword of a newer world with none = %v, want ErrNewerFormat", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, RCONPasswordFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a password file was made in a newer world (lstat: %v)", err)
	}
}
