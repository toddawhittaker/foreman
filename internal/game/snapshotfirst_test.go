package game

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 6.2: a mod change and a game update write a world's files only after
// the snapshot before them. When that snapshot cannot be taken, they fail and
// the world's files, snapshots and game are as they were.

// snapshotFails lists the ways the snapshot before a change can fail. The
// full disk also stops any write that checks for space; the link stops only
// the snapshot.
var snapshotFails = []struct {
	name  string
	setup func(t *testing.T, r *rig, id string)
	want  error
}{
	{"the disk is full", func(t *testing.T, r *rig, id string) {
		t.Cleanup(world.SetSpaceReserveForTest(1 << 62))
	}, world.ErrNoSpace},
	{"the world holds a link", func(t *testing.T, r *rig, id string) {
		// A snapshot refuses a world that holds a link (SPEC 6.8).
		if err := os.Symlink("/etc/hostname", filepath.Join(r.worldDir(id), "link")); err != nil {
			t.Fatal(err)
		}
	}, world.ErrUnsupportedFile},
}

func TestApplyModsWritesNothingWhenTheSnapshotFails(t *testing.T) {
	for _, c := range snapshotFails {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Mods")
			r.putModZip(id, "oldmod", "2.1")
			op := r.modOp(id, "disable oldmod")
			op.Change.Enabled = map[string]bool{"oldmod": false}
			c.setup(t, r, id)
			u := r.record(id, false)
			if err := r.applyMods(id, op); !errors.Is(err, c.want) {
				t.Fatalf("ApplyMods = %v, want %v", err, c.want)
			}
			u.check("mod change without its snapshot")
		})
	}
}

func TestUpdateWritesNothingWhenTheSnapshotFails(t *testing.T) {
	for _, c := range snapshotFails {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.versionWorld("Update", "2.0.77", "2.0.77-no-space-age.zip")
			r.game.SetImage(ImageRef("2.1.24"), true)
			c.setup(t, r, id)
			u := r.record(id, false)
			err := r.c.Update(context.Background(), id, "2.1.24", admin, StopOptions{}, StartOptions{})
			if !errors.Is(err, c.want) {
				t.Fatalf("Update = %v, want %v", err, c.want)
			}
			u.check("update without its snapshot")
			if v := r.metaVersion(id); v != "2.0.77" {
				t.Errorf("world at %s, want 2.0.77", v)
			}
		})
	}
}
