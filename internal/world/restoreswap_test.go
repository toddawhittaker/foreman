package world

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SPEC 6.5, 9.4, ADR 0014: a restore whose swap fails after the run's
// marker was moved aside puts the marker back, so the run is as it was, and
// leaves the live world as it was with nothing half-done beside it.
func TestARestoreFailingInTheSwapKeepsTheRunAndTheWorld(t *testing.T) {
	m, id, dir := modRunWorld(t)
	clock := t0
	m.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	first := stoppedChange(t, m, id, settingsChange("one"))
	manual, err := m.TakeSnapshot(id, "mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	live := diskTree(t, dir)
	marker := filepath.Join(m.dirs.Snapshots, id, modRunFile)
	m.midSwap = func() error {
		if _, err := os.Stat(marker); err == nil {
			t.Error("the run's marker was still in place during the swap")
		}
		return errors.New("the swap failed")
	}
	if _, err := m.Restore(t.Context(), id, manual.Name, "alice"); err == nil {
		t.Fatal("the restore worked; the test needs it to fail in the swap")
	}
	m.midSwap = nil
	run, ok := m.ModRunSnapshot(id)
	if !ok || run.Name != first.Name {
		t.Errorf("a failed restore ended the run: %q %v", run.Name, ok)
	}
	sameDisk(t, "the live world", diskTree(t, dir), live)
	noLeftovers(t, m)
}

// SPEC 6.5: a world whose folder is gone while a copy set aside by an
// unfinished restore is beside it was not deleted. Restore refuses it, and
// neither makes the folder again nor touches the copy; recovery at startup
// puts it back.
func TestRestoreRefusesAMissingWorldWithASetAsideCopy(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	snap, err := m.TakeSnapshot(id, "target", "alice")
	if err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	old := filepath.Join(m.dirs.Worlds, PrefixRestoreOld+id+"-0123456789abcdef")
	if err := os.Rename(w, old); err != nil {
		t.Fatal(err)
	}
	set := diskTree(t, old)

	if _, err := m.Restore(t.Context(), id, snap.Name, "alice"); !errors.Is(err, ErrRestoreInterrupted) {
		t.Fatalf("Restore = %v, want ErrRestoreInterrupted", err)
	}
	if _, err := os.Lstat(w); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused restore made the world's folder: %v", err)
	}
	sameDisk(t, "the set-aside copy", diskTree(t, old), set)
}

// SPEC 6.5: startup recovery removes a set-aside copy only when the world's
// folder is the one that restore swapped in. A folder made again some other
// way, here by hand, leaves both kept.
func TestRecoverKeepsASetAsideCopyWhenTheWorldWasMadeAgain(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	w := filepath.Join(m.dirs.Worlds, id)
	old := filepath.Join(m.dirs.Worlds, PrefixRestoreOld+id+"-0123456789abcdef")
	if err := os.Rename(w, old); err != nil {
		t.Fatal(err)
	}
	set := diskTree(t, old)
	if err := os.MkdirAll(filepath.Join(w, SavesDir), 0o750); err != nil {
		t.Fatal(err)
	}
	writeAt(t, filepath.Join(w, SavesDir, "other.zip"), "made again", t0)
	again := diskTree(t, w)

	if err := m.Recover(quiet); err != nil {
		t.Fatal(err)
	}
	sameDisk(t, "the set-aside copy", diskTree(t, old), set)
	sameDisk(t, "the world made again", diskTree(t, w), again)
}

// SPEC 5.1, 6.5: a restore of a world whose own world.json cannot be read is
// refused before anything is written: no "Before restore" snapshot holding
// the broken file, and the world as it was.
func TestRestoreRefusesAnUnreadableWorldJSON(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	snap, err := m.TakeSnapshot(id, "target", "alice")
	if err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	// Replaced, not written through: the snapshot's copy may share its inode.
	p := filepath.Join(w, MetaFile)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	writeAt(t, p, "not json", t0)
	live := diskTree(t, w)

	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	before, err := m.RestoreHeld(t.Context(), id, snap.Name, "alice")
	unlock()
	if err == nil {
		t.Fatal("RestoreHeld = nil, want the read's error")
	}
	if before.Name != "" {
		t.Errorf("a refused restore returned an undo snapshot %s", before.Name)
	}
	if list, _ := m.Snapshots(id); len(list) != 1 {
		t.Errorf("%d snapshots, want only the target", len(list))
	}
	sameDisk(t, "the world", diskTree(t, w), live)
	noLeftovers(t, m)
}

// SPEC 6.5: a restore whose swap worked but could not remove the copy it set
// aside leaves that copy for startup recovery. A second restore of the world
// before the restart is refused with ErrRestoreInterrupted, and the copy is
// kept, so nothing set aside by one restore is lost to the next.
func TestRestoreRefusesWhileASetAsideCopyRemains(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes a folder whatever its mode")
	}
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	snap, err := m.TakeSnapshot(id, "target", "alice")
	if err != nil {
		t.Fatal(err)
	}
	var old string
	// The copy cannot be emptied, so RemoveAll(old) after the swap fails.
	m.midSwap = func() error {
		matches, err := filepath.Glob(filepath.Join(m.dirs.Worlds, PrefixRestoreOld+id+"-*"))
		if err != nil || len(matches) != 1 {
			return errors.New("the test found no set-aside copy")
		}
		old = matches[0]
		return os.Chmod(filepath.Join(old, SavesDir), 0o500) //nolint:gosec // makes removal fail
	}
	if _, err := m.Restore(t.Context(), id, snap.Name, "alice"); err != nil {
		t.Fatalf("the first restore = %v, want it to work", err)
	}
	m.midSwap = nil
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(old, SavesDir), 0o750) }) //nolint:gosec // lets the temp folder go
	set := diskTree(t, old)
	live := diskTree(t, filepath.Join(m.dirs.Worlds, id))
	snapshots, err := m.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Restore(t.Context(), id, snap.Name, "alice"); !errors.Is(err, ErrRestoreInterrupted) {
		t.Fatalf("the second restore = %v, want ErrRestoreInterrupted", err)
	}
	sameDisk(t, "the set-aside copy", diskTree(t, old), set)
	sameDisk(t, "the live world", diskTree(t, filepath.Join(m.dirs.Worlds, id)), live)
	if again, _ := m.Snapshots(id); len(again) != len(snapshots) {
		t.Errorf("the refused restore took a snapshot: %d, was %d", len(again), len(snapshots))
	}
}
