package game

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// writeNewerFormat rewrites world.json with a format_version newer than
// this Foreman's, as a newer Foreman would leave it. WriteMeta refuses that
// write, so the file is edited as JSON.
func (r *rig) writeNewerFormat(id string) {
	r.t.Helper()
	p := filepath.Join(r.worldDir(id), world.MetaFile)
	b, err := os.ReadFile(p) //nolint:gosec // a test's own temp folder
	if err != nil {
		r.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		r.t.Fatal(err)
	}
	m["format_version"] = world.FormatVersion + 1
	if b, err = json.Marshal(m); err != nil {
		r.t.Fatal(err)
	}
	r.writeFile(id, world.MetaFile, b)
}

// savesState is every file in the world's saves folder with its size and
// modification time.
func (r *rig) savesState(id string) map[string]string {
	r.t.Helper()
	dir := filepath.Join(r.worldDir(id), world.SavesDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			r.t.Fatal(err)
		}
		out[e.Name()] = info.ModTime().Format(time.RFC3339Nano) + " " + info.Mode().String()
	}
	return out
}

// SPEC 5.1: a world a newer Foreman wrote cannot be changed, and a start
// changes it (the mod list, the chosen save's time, the autosave tidy). So
// Start, Restart and a restore that would start the game again all refuse
// it before a container is made, and its saves folder and mods folder are
// left as they were.
func TestNewerFormatWorldIsNotStarted(t *testing.T) {
	cases := []struct {
		name    string
		running bool
		act     func(r *rig, id, snap string) error
	}{
		{"start", false, func(r *rig, id, _ string) error {
			return r.c.Start(context.Background(), id, admin, StartOptions{})
		}},
		{"restart stopped", false, func(r *rig, id, _ string) error {
			return r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
		}},
		{"restart running", true, func(r *rig, id, _ string) error {
			return r.c.Restart(context.Background(), id, admin, StopOptions{}, StartOptions{})
		}},
		{"restore running", true, func(r *rig, id, snap string) error {
			_, err := r.c.Restore(context.Background(), id, admin, snap, StopOptions{})
			return err
		}},
		{"restore stopped", false, func(r *rig, id, snap string) error {
			_, err := r.c.Restore(context.Background(), id, admin, snap, StopOptions{})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			id := r.newWorld("Alpha")
			// Autosaves a tidy would rename, and a chosen save a start would
			// touch, so any change to the folder shows.
			old := time.Now().Add(-2 * time.Hour)
			r.putSave(id, "2.1.24-no-space-age.zip", "_autosave3.zip", old)
			r.putSave(id, "2.1.24-no-space-age.zip", "_autosave7.zip", old.Add(time.Minute))
			if err := r.worlds.SetLoadSave(id, "base.zip"); err != nil {
				t.Fatal(err)
			}
			snap, err := r.worlds.TakeSnapshot(id, "before", admin.Username)
			if err != nil {
				t.Fatal(err)
			}
			if tc.running {
				r.start(id)
			}
			modList := filepath.Join(r.worldDir(id), world.ModsDir, world.ModListFile)
			if err := os.Remove(modList); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			r.writeNewerFormat(id)
			saves := r.savesState(id)
			creates := len(r.calls("POST /containers/create"))
			audits := len(r.audit.list())

			err = tc.act(r, id, snap.Name)
			if !errors.Is(err, world.ErrNewerFormat) {
				t.Fatalf("%s = %v, want the newer-format refusal", tc.name, err)
			}
			if n := len(r.calls("POST /containers/create")) - creates; n != 0 {
				t.Errorf("%d containers created for a newer Foreman's world", n)
			}
			if _, err := os.Stat(modList); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("mod-list.json was written (stat: %v)", err)
			}
			if got := r.savesState(id); !maps.Equal(got, saves) {
				t.Errorf("saves folder changed:\n got %v\nwant %v", got, saves)
			}
			// A refused action leaves a running game running: the refusal
			// comes before the stop, so no player is kicked for nothing.
			if tc.running {
				if st := r.c.Status(id); st.State != StateRunning {
					t.Errorf("game state %q after the refusal, want it still running", st.State)
				}
			}
			for _, e := range r.audit.list()[audits:] {
				if e.Action == AuditRestore {
					t.Errorf("a restore was audited for a world it may not change: %+v", e)
				}
			}
		})
	}
}

// SPEC 5.1, 12.9: the refused start is audited as a refusal.
func TestNewerFormatStartIsAuditedAsRefused(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Alpha")
	r.writeNewerFormat(id)
	before := len(r.audit.list())
	if err := r.c.Start(context.Background(), id, admin, StartOptions{}); !errors.Is(err, world.ErrNewerFormat) {
		t.Fatalf("start = %v, want the newer-format refusal", err)
	}
	added := r.audit.list()[before:]
	if len(added) != 1 || added[0].Action != AuditStartRefused {
		t.Errorf("audit entries %+v, want one start-refused", added)
	}
}

// SPEC 5.1, 8.14: a players read of a world a newer Foreman wrote keeps
// nothing, since keeping it writes players.json into the world, and the view
// shows no failure for it.
func TestNewerFormatPlayersReadWritesNothing(t *testing.T) {
	r := newSeedRig(t)
	r.writeNewerFormat(r.id)
	v := r.view()
	if r.count() == 0 {
		t.Fatal("no players read ran, so nothing was tested")
	}
	if _, ok := r.record(); ok {
		t.Error("players.json was written into a newer Foreman's world")
	}
	if v.State == SavePlayersTrackedOnly {
		t.Errorf("view %+v shows a failure for a newer Foreman's world", v)
	}
}
