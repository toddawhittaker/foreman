package world

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// modFileEdges are mod file names at the edges of the name_version rule.
// No mod on the portal has one of these shapes; they pin what each reader
// of the mods folder makes of them.
var modFileEdges = []string{
	"foo.zip",
	"foo_1.zip",
	"foo_1.0.zip",
	"foo_1.2.3.4.zip",
	"foo_1.2.3.4.5.zip",
	"foo-bar_1.0.0.zip",
	"_1.0.zip",
	"foo_.zip",
	".foo_1.0.zip",
	"foo_1.0.0.ZIP",
	"my_mod_name_2.0.1.zip",
}

// oneModFileRoot is a world folder whose mods folder holds the one file.
func oneModFileRoot(t *testing.T, file string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	mods := filepath.Join(dir, ModsDir)
	if err := os.MkdirAll(mods, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, file), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// TestModFromFileNameEdges pins the split Manager.Mods uses, the reference
// for every other reader of the mods folder.
func TestModFromFileNameEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "foo=",
		"foo_1.zip":             "foo_1=",
		"foo_1.0.zip":           "foo=1.0",
		"foo_1.2.3.4.zip":       "foo=1.2.3.4",
		"foo_1.2.3.4.5.zip":     "foo_1.2.3.4.5=",
		"foo-bar_1.0.0.zip":     "foo-bar=1.0.0",
		"_1.0.zip":              "_1.0=",
		"foo_.zip":              "foo_=",
		".foo_1.0.zip":          ".foo=1.0",
		"foo_1.0.0.ZIP":         "foo_1.0.0.ZIP=",
		"my_mod_name_2.0.1.zip": "my_mod_name=2.0.1",
	}
	for _, file := range modFileEdges {
		m := modFromFileName(strings.TrimSuffix(file, ".zip"))
		if got := m.Name + "=" + m.Version; got != want[file] {
			t.Errorf("%s: %q, want %q", file, got, want[file])
		}
	}
}

// TestPresentModsEdges pins which mod names a lone file in the mods folder
// makes present to the start check.
func TestPresentModsEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "foo",
		"foo_1.zip":             "foo,foo_1",
		"foo_1.0.zip":           "foo,foo_1.0",
		"foo_1.2.3.4.zip":       "foo,foo_1.2.3.4",
		"foo_1.2.3.4.5.zip":     "foo,foo_1.2.3.4.5",
		"foo-bar_1.0.0.zip":     "foo-bar,foo-bar_1.0.0",
		"_1.0.zip":              "_1.0",
		"foo_.zip":              "foo,foo_",
		".foo_1.0.zip":          ".foo,.foo_1.0",
		"foo_1.0.0.ZIP":         "",
		"my_mod_name_2.0.1.zip": "my_mod_name,my_mod_name_2.0.1",
	}
	for _, file := range modFileEdges {
		present, err := presentMods(oneModFileRoot(t, file))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for name := range present {
			names = append(names, name)
		}
		slices.Sort(names)
		if got := strings.Join(names, ","); got != want[file] {
			t.Errorf("%s: %q, want %q", file, got, want[file])
		}
	}
}

// TestNewestZipsEdges pins which mod a lone zip is the newest file of.
func TestNewestZipsEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "",
		"foo_1.zip":             "foo",
		"foo_1.0.zip":           "foo",
		"foo_1.2.3.4.zip":       "foo",
		"foo_1.2.3.4.5.zip":     "foo",
		"foo-bar_1.0.0.zip":     "foo-bar",
		"_1.0.zip":              "",
		"foo_.zip":              "foo",
		".foo_1.0.zip":          ".foo",
		"foo_1.0.0.ZIP":         "",
		"my_mod_name_2.0.1.zip": "my_mod_name",
	}
	for _, file := range modFileEdges {
		var names []string
		for name, f := range newestZips(oneModFileRoot(t, file)) {
			if f != file {
				t.Errorf("%s: mod %s has file %s", file, name, f)
			}
			names = append(names, name)
		}
		if got := strings.Join(names, ","); got != want[file] {
			t.Errorf("%s: %q, want %q", file, got, want[file])
		}
	}
}
