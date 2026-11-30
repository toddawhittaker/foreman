package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// TestReadModStateFileNameEdges pins which mod and version the undo reads
// from a lone zip at the edges of the name_version rule.
func TestReadModStateFileNameEdges(t *testing.T) {
	want := map[string]string{
		"foo.zip":               "foo=",
		"foo_1.zip":             "foo_1=",
		"foo_1.0.zip":           "foo=1.0",
		"foo_1.2.3.4.zip":       "foo=1.2.3.4",
		"foo_1.2.3.4.5.zip":     "foo_1.2.3.4.5=",
		"foo-bar_1.0.0.zip":     "foo-bar=1.0.0",
		"_1.0.zip":              "_1.0=",
		"foo_.zip":              "foo_=",
		".foo_1.0.zip":          "",
		"foo_1.0.0.ZIP":         "",
		"my_mod_name_2.0.1.zip": "my_mod_name=2.0.1",
	}
	for file, w := range want {
		dir := t.TempDir()
		mods := filepath.Join(dir, world.ModsDir)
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
		st, err := readModState(root)
		_ = root.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for name, version := range st.zips {
			got = append(got, name+"="+version)
		}
		if g := strings.Join(got, ","); g != w {
			t.Errorf("%s: %q, want %q", file, g, w)
		}
	}
}
