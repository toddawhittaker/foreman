package world

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
)

// The Manager's reads see a world's folder as its root does (SPEC 14.5): a
// missing world is fs.ErrNotExist, a link out of the world is refused, and
// a save upload's temp file is the only one RemoveSaveTemp removes.
func TestManagerReads(t *testing.T) {
	m, _ := newTestManager(t)
	id, err := m.Create(t.Context(), "Reads", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.FolderThere(id); err != nil {
		t.Errorf("FolderThere: %v", err)
	}
	if err := m.FolderThere("gone"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("FolderThere of a missing world: %v", err)
	}
	if meta, err := m.Meta(id); err != nil || meta.Name != "Reads" {
		t.Errorf("Meta: %+v %v", meta, err)
	}
	if has, err := m.HasModList("gone"); has || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("HasModList of a missing world: %v %v", has, err)
	}

	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(m.Dirs().Worlds, id, "leak")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadFile(id, "leak", 10); err == nil {
		t.Error("ReadFile followed a link out of the world")
	}
	if f, _, err := m.OpenFile(id, "leak"); err == nil {
		_ = f.Close()
		t.Error("OpenFile followed a link out of the world")
	}

	f, temp, err := m.CreateSaveTemp(id)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if path.Dir(temp) != SavesDir {
		t.Errorf("temp %q is not in the saves folder", temp)
	}
	if err := m.RemoveSaveTemp(id, MetaFile); err == nil {
		t.Error("RemoveSaveTemp removed a file it did not make")
	}
	if _, err := m.Lstat(id, MetaFile); err != nil {
		t.Errorf("world.json: %v", err)
	}
	if err := m.RemoveSaveTemp(id, temp); err != nil {
		t.Errorf("RemoveSaveTemp: %v", err)
	}
	if _, err := m.Lstat(id, temp); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the temp file remains: %v", err)
	}
}

// A missing world folder is ErrWorldGone (and still fs.ErrNotExist), a
// missing file in a world that is there is only fs.ErrNotExist.
func TestReadsTellAMissingWorldFromAMissingFile(t *testing.T) {
	m, _ := newTestManager(t)
	id, err := m.Create(t.Context(), "Present", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Lstat(id, "nothing")
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrWorldGone) {
		t.Errorf("a missing file: %v", err)
	}
	_, err = m.ReadFile(id, "nothing", 10)
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrWorldGone) {
		t.Errorf("a missing file: %v", err)
	}
	for name, err := range map[string]error{
		"Lstat":    func() error { _, err := m.Lstat("absent", "x"); return err }(),
		"ReadFile": func() error { _, err := m.ReadFile("absent", "x", 10); return err }(),
		"OpenFile": func() error { _, _, err := m.OpenFile("absent", "x"); return err }(),
		"Folder":   m.FolderThere("absent"),
	} {
		if !errors.Is(err, ErrWorldGone) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s of a missing world: %v", name, err)
		}
	}
}

// A folder where a file is read is ErrNotRegular, not a missing file, so a
// caller that reads a missing file as "nothing there" does not read it so.
func TestReadsOfANonRegularFile(t *testing.T) {
	m, _ := newTestManager(t)
	id, err := m.Create(t.Context(), "Folder", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(m.Dirs().Worlds, id, "adir"), DirMode); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadFile(id, "adir", 10); !errors.Is(err, ErrNotRegular) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile of a folder: %v", err)
	}
	if f, _, err := m.OpenFile(id, "adir"); !errors.Is(err, ErrNotRegular) || errors.Is(err, fs.ErrNotExist) {
		if f != nil {
			_ = f.Close()
		}
		t.Errorf("OpenFile of a folder: %v", err)
	}
}
