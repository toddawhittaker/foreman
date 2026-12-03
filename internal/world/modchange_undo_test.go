package world

import (
	"bytes"
	"errors"
	"log/slog"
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
		if strings.HasPrefix(e.Name(), PrefixPartial) || strings.HasPrefix(e.Name(), PrefixModUndo) {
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
			if !strings.Contains(err.Error(), "the old mods were put back") {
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
// clears it. modStepFault is one global, so tests that set it must not run
// in parallel.
func setModStepFault(f func(string) error) func() {
	modStepFault = f
	return func() { modStepFault = nil }
}

// SPEC 6.2, 9.4: a crash part way through a mod change leaves the zips it
// set aside in a folder named for the world. The next start puts them back
// and warns, instead of throwing them away as a leftover.
func TestRecoverModUndoPutsBackTheZipsACrashLeftAside(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	if err := m.EnsureModList(id); err != nil {
		t.Fatal(err)
	}
	putModFor(t, dir, "flib", "0.16.1", "2.0")
	putModFor(t, dir, "gone", "1.0.0", "2.0")
	change := ModChange{
		Add:    []string{stage(t, m, "flib", "0.16.2")},
		Remove: []string{"flib_0.16.1.zip", "gone_1.0.0.zip"},
	}
	// A panic at the list step stands in for a crash: no rollback runs.
	t.Cleanup(setModStepFault(func(s string) error {
		if s == modStepList {
			panic("crash")
		}
		return nil
	}))
	func() {
		defer func() { _ = recover() }()
		_ = m.ApplyModsHeld(id, taken(t, m, id), change, fingerprint(t, m, id))
	}()
	left := worldsTop(t, m)
	if len(left) != 1 || !strings.HasPrefix(left[0], PrefixModUndo+id+"-") {
		t.Fatalf("after the crash the top of the worlds folder holds %v, want one folder for world %s", left, id)
	}
	if isLeftover(left[0]) {
		t.Fatalf("%s is thrown away by startup recovery as a leftover", left[0])
	}

	var logs bytes.Buffer
	RecoverModUndo(m.Dirs().Worlds, slog.New(slog.NewTextHandler(&logs, nil)))

	mods := filepath.Join(dir, ModsDir)
	for _, f := range []string{"flib_0.16.1.zip", "gone_1.0.0.zip", "flib_0.16.2.zip"} {
		if !exists(filepath.Join(mods, f)) {
			t.Errorf("%s is not in the mods folder after recovery", f)
		}
	}
	if left := worldsTop(t, m); len(left) != 0 {
		t.Errorf("left at the top of the worlds folder: %v", left)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "world="+id) || !strings.Contains(out, LabelBeforeMods) {
		t.Errorf("recovery log %q does not warn naming the world and the %q snapshot", out, LabelBeforeMods)
	}
}

// A set-aside zip whose name the mods folder already holds is not put over
// it, and a folder whose world is gone is removed.
func TestRecoverModUndoKeepsWhatIsThereAndDropsAGoneWorld(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	putModFor(t, dir, "same", "1.0.0", "2.0")
	kept, err := os.ReadFile(filepath.Join(dir, ModsDir, "same_1.0.0.zip")) //nolint:gosec // a test temp folder
	if err != nil {
		t.Fatal(err)
	}
	worlds := m.Dirs().Worlds
	undo := filepath.Join(worlds, PrefixModUndo+id+"-0123456789abcdef")
	gone := filepath.Join(worlds, PrefixModUndo+"no-such-world-0123456789abcdef")
	for _, d := range []string{undo, gone} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(undo, "same_1.0.0.zip"), "set aside")
	writeFile(t, filepath.Join(gone, "x_1.0.0.zip"), "set aside")

	RecoverModUndo(worlds, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))

	if got, _ := os.ReadFile(filepath.Join(dir, ModsDir, "same_1.0.0.zip")); !bytes.Equal(got, kept) { //nolint:gosec // a test temp folder
		t.Error("a set-aside zip replaced the file of the same name in the mods folder")
	}
	if left := worldsTop(t, m); len(left) != 0 {
		t.Errorf("left at the top of the worlds folder: %v", left)
	}
}

// SPEC 6.2, 9.4: startup recovery puts a zip a crashed mod change set
// aside back in its world's mods folder.
func TestRecoverPutsBackASetAsideModZip(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	undo := filepath.Join(m.Dirs().Worlds, PrefixModUndo+id+"-0123456789abcdef")
	if err := os.Mkdir(undo, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(undo, "old_1.0.0.zip"), "set aside")

	if err := m.Recover(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))); err != nil {
		t.Fatal(err)
	}

	if got, _ := os.ReadFile(filepath.Join(dir, ModsDir, "old_1.0.0.zip")); string(got) != "set aside" { //nolint:gosec // a test temp folder
		t.Errorf("the set-aside zip was not put back: %q", got)
	}
	if left := worldsTop(t, m); len(left) != 0 {
		t.Errorf("left at the top of the worlds folder: %v", left)
	}
}
