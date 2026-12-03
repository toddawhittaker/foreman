package world

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// folderState is every file under dir with its bytes, and world.json.
func folderState(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // a test temp folder
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// worldsTop lists what is left at the top of the worlds folder besides the
// worlds themselves.
func worldsTop(t *testing.T, m *Manager) []string {
	t.Helper()
	entries, err := os.ReadDir(m.Dirs().Worlds)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), PrefixPartial) {
			out = append(out, e.Name())
		}
	}
	return out
}

// SPEC 6.2, 9.2 to 9.4: a mod change that fails part way leaves the mods
// folder, its list, its settings and the record of chosen mods as they
// were, so the next start sees the old complete state and never a mix,
// such as a new zip enabled by the old list.
func TestApplyModsThatFailsPartWayPutsEverythingBack(t *testing.T) {
	for _, step := range []string{modStepPlaced, modStepList, modStepSettings, modStepChosen} {
		t.Run(step, func(t *testing.T) {
			m, id, dir := checkWorld(t, "2.0.77", false)
			if err := m.EnsureModList(id); err != nil {
				t.Fatal(err)
			}
			putModFor(t, dir, "flib", "0.16.1", "2.0")
			putModFor(t, dir, "gone", "1.0.0", "2.0")
			putModFor(t, dir, "same", "1.0.0", "2.0")
			writeFile(t, filepath.Join(dir, ModsDir, ModSettingsFile), "old settings")
			before := folderState(t, dir)
			change := ModChange{
				Add:      []string{stage(t, m, "flib", "0.16.2"), stage(t, m, "dep", "1.0.0"), stage(t, m, "same", "1.0.0")},
				Remove:   []string{"flib_0.16.1.zip", "gone_1.0.0.zip"},
				Settings: []byte("new settings"),
				Chosen:   []string{"flib"},
			}
			fault := errors.New("injected fault")
			t.Cleanup(setModStepFault(func(s string) error {
				if s == step {
					return fault
				}
				return nil
			}))
			err := m.ApplyModsHeld(id, taken(t, m, id), change, fingerprint(t, m, id))
			if !errors.Is(err, fault) {
				t.Fatalf("ApplyModsHeld = %v, want the fault", err)
			}
			if !strings.Contains(err.Error(), "nothing was changed") {
				t.Errorf("the error %q does not say the change was undone", err)
			}
			if after := folderState(t, dir); !maps.Equal(before, after) {
				for k, v := range after {
					if before[k] != v {
						t.Errorf("%s changed or appeared", k)
					}
				}
				for k := range before {
					if _, ok := after[k]; !ok {
						t.Errorf("%s is gone", k)
					}
				}
			}
			if left := worldsTop(t, m); len(left) != 0 {
				t.Errorf("left at the top of the worlds folder: %v", left)
			}
		})
	}
}

// With no fault the same change applies whole and leaves nothing behind.
func TestApplyModsWholeChangeLeavesNoUndoFolder(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	putModFor(t, dir, "flib", "0.16.1", "2.0")
	change := ModChange{Add: []string{stage(t, m, "flib", "0.16.2")}, Remove: []string{"flib_0.16.1.zip"}, Settings: []byte("s"), Chosen: []string{"flib"}}
	if err := m.ApplyModsHeld(id, taken(t, m, id), change, fingerprint(t, m, id)); err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(dir, ModsDir)
	if !exists(filepath.Join(mods, "flib_0.16.2.zip")) || exists(filepath.Join(mods, "flib_0.16.1.zip")) {
		t.Error("zips not as asked")
	}
	if left := worldsTop(t, m); len(left) != 0 {
		t.Errorf("left at the top of the worlds folder: %v", left)
	}
}

// setModStepFault sets the fault for a test and returns the function that
// clears it.
func setModStepFault(f func(string) error) func() {
	modStepFault = f
	return func() { modStepFault = nil }
}
