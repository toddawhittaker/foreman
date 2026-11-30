package world

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// SPEC 5.1: a world.json swapped for a newer Foreman's between the tidy's
// plan and its file changes stops the tidy; no save is renamed or removed.
func TestAutosaveTidyCatchesANewerWorldAfterThePlan(t *testing.T) {
	var names []string
	for n := 1; n <= 12; n++ {
		names = append(names, autosaveName(n))
	}
	m, id, dir := tidyWorld(t, names...)
	plan, ok, err := m.PlanAutosaveTidyHeld(id, 10, "")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	before := dirState(t, dir)
	markNewer(t, dir)
	if err := m.ApplyAutosaveTidyHeld(id, taken(t, m, id), plan); !errors.Is(err, ErrNewerFormat) {
		t.Fatalf("ApplyAutosaveTidyHeld = %v, want ErrNewerFormat", err)
	}
	if after := dirState(t, dir); !maps.Equal(after, before) {
		t.Errorf("the saves changed:\n%v\nwant\n%v", after, before)
	}
}

// SPEC 5.1: a world.json swapped for a newer Foreman's while the players
// record is written is caught; players.json is not written.
func TestWritePlayersRecordCatchesANewerWorldSwappedIn(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	m.beforeNewerCheck = func() { markNewer(t, dir) }
	if err := m.WritePlayersRecord(id, []byte(`{"format_version":1}`)); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("WritePlayersRecord = %v, want ErrNewerFormat", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, PlayersFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("players.json was written (lstat: %v)", err)
	}
	noTemps(t, dir)
}

// SPEC 5.1, 14.8: a world.json swapped for a newer Foreman's while a missing
// RCON password file is made is caught: no file is made.
func TestRCONPasswordCreateCatchesANewerWorldSwappedIn(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	m.beforeNewerCheck = func() { markNewer(t, dir) }
	if _, err := m.RCONPassword(id); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("RCONPassword = %v, want ErrNewerFormat", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, RCONPasswordFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a password file was made in a newer world (lstat: %v)", err)
	}
	noTemps(t, filepath.Join(dir, ConfigDir))
}

// SPEC 5.1, 14.8: a world.json swapped for a newer Foreman's before a wide
// password file is narrowed is caught: the file is read as it is.
func TestRCONPasswordNarrowCatchesANewerWorldSwappedIn(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	putRCONPassword(t, dir, 0o644)
	m.beforeNewerCheck = func() { markNewer(t, dir) }
	pw, err := m.RCONPassword(id)
	if err != nil || pw.Reveal() != "kept" {
		t.Fatalf("RCONPassword = %v, %v; want the existing password", pw, err)
	}
	if got := mode(t, filepath.Join(dir, RCONPasswordFile)); got != 0o644 {
		t.Errorf("mode %v, want it left at 0644", got)
	}
}

// noTemps fails when dir holds a temp file a write left behind.
func noTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), PrefixPartial) {
			t.Errorf("temp file %s left behind", e.Name())
		}
	}
}
