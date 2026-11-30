package game

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 7.11: a chosen save applies once. When the reset of the choice fails
// after the start that loaded it reached the game, the next start tries the
// reset again before it loads anything, refuses while the reset still
// fails, and never loads the chosen save over the play saved since.
func TestFailedResetOfTheChosenSaveIsRetriedBeforeTheNextStart(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Chosen once")
	r.putSave(id, "2.1.24-no-space-age.zip", "newer.zip", time.Now().Add(-time.Minute))
	if err := r.worlds.SetLoadSave(id, "base.zip"); err != nil {
		t.Fatal(err)
	}
	var failing atomic.Bool
	failing.Store(true)
	diskFull := errors.New("no space left on device")
	r.c.clearLoadSave = func(id, name string) error {
		if failing.Load() {
			return diskFull
		}
		return r.worlds.ClearLoadSave(id, name)
	}
	r.start(id)
	if got := loadSaveOf(t, r, id); got != "base.zip" {
		t.Fatalf("load_save %q after the failed reset, want it still base.zip", got)
	}
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	// The game saved play after the chosen save loaded.
	r.putSave(id, "2.1.24-no-space-age.zip", "_autosave1.zip", time.Now())

	creates := len(r.calls("POST /containers/create"))
	err := r.c.Start(context.Background(), id, admin, StartOptions{})
	if !errors.Is(err, diskFull) || !errors.Is(err, ErrLoadSaveNotReset) {
		t.Fatalf("start with the reset still failing = %v, want it refused with the reset's error", err)
	}
	// The refusal names the next step, not only the cause (SPEC 17.9).
	if !strings.HasSuffix(err.Error(), "then start again") {
		t.Errorf("refusal %q does not say what to do next", err)
	}
	if n := len(r.calls("POST /containers/create")); n != creates {
		t.Error("a container was made while the stale choice stood")
	}
	if newest := newestSaveOf(t, r, id); newest != "_autosave1.zip" {
		t.Errorf("newest save %q after the refused start, want _autosave1.zip untouched", newest)
	}

	failing.Store(false)
	r.start(id)
	if newest := newestSaveOf(t, r, id); newest != "_autosave1.zip" {
		t.Errorf("the next start made %q newest, want the latest save _autosave1.zip to load", newest)
	}
	if got := loadSaveOf(t, r, id); got != "" {
		t.Errorf("load_save %q after the retried reset, want none", got)
	}
}

// SPEC 7.11: the admin chooses the save again after a start whose reset of
// the choice failed. The new choice is the admin's latest wish, so the next
// start loads it: the retry of the old reset must not wipe it.
func TestChoosingASaveAgainKeepsItFromTheFailedResetsRetry(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Chosen twice")
	if err := r.worlds.SetLoadSave(id, "base.zip"); err != nil {
		t.Fatal(err)
	}
	var failing atomic.Bool
	failing.Store(true)
	r.c.clearLoadSave = func(id, name string) error {
		if failing.Load() {
			return errors.New("no space left on device")
		}
		return r.worlds.ClearLoadSave(id, name)
	}
	r.start(id)
	if err := r.c.Stop(context.Background(), id, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	r.putSave(id, "2.1.24-no-space-age.zip", "_autosave1.zip", time.Now())
	failing.Store(false)
	// The admin chooses the same save again, on purpose.
	if err := r.worlds.SetLoadSave(id, "base.zip"); err != nil {
		t.Fatal(err)
	}
	r.start(id)
	if newest := newestSaveOf(t, r, id); newest != "base.zip" {
		t.Errorf("the start after the new choice made %q newest, want the chosen base.zip to load", newest)
	}
	if got := loadSaveOf(t, r, id); got != "" {
		t.Errorf("load_save %q after the start that loaded it, want none: it applies once", got)
	}
}

func loadSaveOf(t *testing.T, r *rig, id string) string {
	t.Helper()
	root, err := r.worlds.OpenWorld(id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	meta, err := world.ReadMeta(root)
	if err != nil {
		t.Fatal(err)
	}
	return meta.LoadSave
}

func newestSaveOf(t *testing.T, r *rig, id string) string {
	t.Helper()
	s, _, err := r.worlds.NewestSave(id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Name
}
