package game

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// TestWorkFolderModsFileNameEdges pins which mod the definitions run names
// for a lone zip at the edges of the name_version rule.
func TestWorkFolderModsFileNameEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "foo",
		"foo_1.zip":             "foo",
		"foo_1.0.zip":           "foo",
		"foo_1.2.3.4.zip":       "foo",
		"foo_1.2.3.4.5.zip":     "foo",
		"foo-bar_1.0.0.zip":     "foo-bar",
		"_1.0.zip":              "",
		"foo_.zip":              "foo_",
		".foo_1.0.zip":          "",
		"foo_1.0.0.ZIP":         "",
		"my_mod_name_2.0.1.zip": "my_mod_name",
	}
	for file, w := range want {
		dir := t.TempDir()
		mods := filepath.Join(dir, "w", world.ModsDir)
		if err := os.MkdirAll(mods, 0o750); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(mods, file), "x")
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := workFolderMods(root, "w")
		_ = root.Close()
		if err != nil {
			t.Fatal(err)
		}
		if g := strings.Join(got, ","); g != w {
			t.Errorf("%s: %q, want %q", file, g, w)
		}
	}
}
