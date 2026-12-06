package world

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The status strip names the live world from its metadata (DESIGN 6): the
// name it was given, the id when world.json has none, and not-exist for an
// id that is not a world or not a valid id.
func TestManagerName(t *testing.T) {
	m, _ := newTestManager(t)
	id := seedWorld(t, m)
	if got, err := m.Name(id); err != nil || got != "Base" {
		t.Errorf("Name(%q) = %q, %v; want Base", id, got, err)
	}
	get, err := m.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Name(id); got != get.Name {
		t.Errorf("Name %q differs from Get's %q", got, get.Name)
	}

	if err := os.WriteFile(filepath.Join(m.dirs.Worlds, id, MetaFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Name(id); err != nil || got != id {
		t.Errorf("unreadable world.json: Name = %q, %v; want the id", got, err)
	}

	for _, bad := range []string{"missing", "../etc", ""} {
		if _, err := m.Name(bad); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Name(%q) error %v, want not exist", bad, err)
		}
	}
}

// SPEC 5.8: the server holds a world name to the form's limit, 100
// characters with no control characters, whichever path the name comes by:
// create, generate, clone and rename alike.
func TestCheckNameShape(t *testing.T) {
	m, _ := newTestManager(t)
	ctx := t.Context()
	src, err := m.Create(ctx, "Source", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"101 characters":           strings.Repeat("a", MaxWorldName+1),
		"a newline":                "two\nlines",
		"a bell":                   "ding\a",
		"a delete":                 "del\x7f",
		"bad UTF-8":                "bad\xff",
		"a right-to-left override": "evil\u202egnp.zip",
		"a zero-width space":       "Base\u200b",
		"a soft hyphen":            "Ba\u00adse",
	}
	for what, name := range bad {
		t.Run(what, func(t *testing.T) {
			if _, err := m.Create(ctx, name, "2.0.72", false); !errors.Is(err, ErrNameBad) {
				t.Errorf("Create: %v, want ErrNameBad", err)
			}
			if _, err := m.Generate(ctx, NewWorld{Name: name, GameVersion: "2.0.77"}); !errors.Is(err, ErrNameBad) {
				t.Errorf("Generate: %v, want ErrNameBad", err)
			}
			if _, err := m.Clone(ctx, src, name, false, nil); !errors.Is(err, ErrNameBad) {
				t.Errorf("Clone: %v, want ErrNameBad", err)
			}
			if err := m.Rename(ctx, src, name); !errors.Is(err, ErrNameBad) {
				t.Errorf("Rename: %v, want ErrNameBad", err)
			}
		})
	}
	if got, _ := m.Name(src); got != "Source" {
		t.Errorf("a refused rename changed the name to %q", got)
	}
	// The limit counts characters, not bytes, and trims first.
	long := " " + strings.Repeat("é", MaxWorldName) + " "
	if err := m.Rename(ctx, src, long); err != nil {
		t.Errorf("100 two-byte characters: %v", err)
	}
	if _, err := m.Create(ctx, "Tab\tinside", "2.0.72", false); !errors.Is(err, ErrNameBad) {
		t.Errorf("a tab: %v", err)
	}
}

// A restore puts back the name the world had, even one an older Foreman let
// through that today's rule refuses, so a snapshot of such a world, or the
// Undo of a later change, still restores (SPEC 5.2, 6.5).
func TestRestoreKeepsANameTheRuleNowRefuses(t *testing.T) {
	for what, old := range map[string]string{
		"150 characters":     strings.Repeat("L", 150),
		"a format character": "Old\u200bname",
	} {
		t.Run(what, func(t *testing.T) {
			m, _ := newTestManager(t)
			id := seedWorld(t, m)
			meta, err := m.Meta(id)
			if err != nil {
				t.Fatal(err)
			}
			meta.Name = old
			b, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(m.dirs.Worlds, id, MetaFile), b, 0o600); err != nil {
				t.Fatal(err)
			}
			snap, err := m.TakeSnapshot(id, "with the old name", "alice")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.Restore(t.Context(), id, snap.Name, "alice"); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got, _ := m.Name(id); got != old {
				t.Errorf("name after restore %q", got)
			}
		})
	}
}
