package world

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// TestSplitModFileEdges pins the one split every reader of the mods folder
// uses: Manager.Mods's rule, so the world's own mod list is the reference.
func TestSplitModFileEdges(t *testing.T) {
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
		name, version, ok := SplitModFile(strings.TrimSuffix(file, ".zip"))
		if got := name + "=" + version; got != want[file] {
			t.Errorf("%s: %q, want %q", file, got, want[file])
		}
		if ok != (version != "") {
			t.Errorf("%s: ok %v with version %q", file, ok, version)
		}
		if m := modFromFileName(strings.TrimSuffix(file, ".zip")); m.Name != name || m.Version != version {
			t.Errorf("%s: modFromFileName %s=%s, want %s=%s", file, m.Name, m.Version, name, version)
		}
	}
}

// TestPresentModsEdges pins which mod names a lone file in the mods folder
// makes present to the start check.
func TestPresentModsEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "foo",
		"foo_1.zip":             "foo_1",
		"foo_1.0.zip":           "foo,foo_1.0",
		"foo_1.2.3.4.zip":       "foo,foo_1.2.3.4",
		"foo_1.2.3.4.5.zip":     "foo_1.2.3.4.5",
		"foo-bar_1.0.0.zip":     "foo-bar,foo-bar_1.0.0",
		"_1.0.zip":              "_1.0",
		"foo_.zip":              "foo_",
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
		"foo.zip":               "foo",
		"foo_1.zip":             "foo_1",
		"foo_1.0.zip":           "foo",
		"foo_1.2.3.4.zip":       "foo",
		"foo_1.2.3.4.5.zip":     "foo_1.2.3.4.5",
		"foo-bar_1.0.0.zip":     "foo-bar",
		"_1.0.zip":              "_1.0",
		"foo_.zip":              "foo_",
		".foo_1.0.zip":          "",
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

// TestOneModFileSplit fails when a second copy of the name_version split
// appears outside SplitModFile: two copies drift apart on edge names. It
// catches LastIndex and LastIndexByte at an underscore on one line, whatever
// the first argument; a split written with strings.Cut or a named constant
// for the underscore gets past it.
func TestOneModFileSplit(t *testing.T) {
	split := regexp.MustCompile(`LastIndex(Byte)?\(.*('_'|"_")\)`)
	repo := os.DirFS("../..")
	for _, top := range []string{"internal", "cmd"} {
		err := fs.WalkDir(repo, top, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			if p == "internal/world/modfilename.go" {
				return nil
			}
			b, err := fs.ReadFile(repo, p)
			if err != nil {
				return err
			}
			if split.Match(b) {
				t.Errorf("%s splits a name at an underscore; use world.SplitModFile", p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
