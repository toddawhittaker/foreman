package world

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// zipBytes is a zip holding entries, each of the given size.
func zipBytes(t *testing.T, entries map[string]int) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, size := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(bytes.Repeat([]byte("a"), size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// saveZip is a small, good save zip holding content, the same bytes each
// time for the same content.
func saveZip(t *testing.T, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create("save/level.dat0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// SPEC 14.5, 14.6: the zip's directory alone is read; a file that is not
// a zip, an entry that would leave its folder and a stated unpacked size
// over the limit are each refused with their own error.
func TestCheckZip(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	files := map[string][]byte{
		"good.zip":   zipBytes(t, map[string]int{"save/level.dat0": 100, "save/control.lua": 50}),
		"dotdot.zip": zipBytes(t, map[string]int{"../evil": 1}),
		"abs.zip":    zipBytes(t, map[string]int{"/etc/passwd": 1}),
		"big.zip":    zipBytes(t, map[string]int{"a": 600, "b": 600}),
		"notzip.zip": []byte("hello"),
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkZip(root, "good.zip", 1000); err != nil {
		t.Errorf("good: %v", err)
	}
	for name, want := range map[string]error{
		"dotdot.zip": ErrUnsafeEntry, "abs.zip": ErrUnsafeEntry, "notzip.zip": ErrNotZip,
	} {
		if err := checkZip(root, name, 1000); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	if err := checkZip(root, "big.zip", 1000); !errors.As(err, new(UnpackLimitError)) || err.(UnpackLimitError).Limit != 1000 { //nolint:errorlint // As checked it
		t.Errorf("big: %v, want the unpack limit of 1000", err)
	}
	if err := checkZip(root, "../outside.zip", 1000); err == nil {
		t.Error("opened a file outside the root")
	}
}

// badZips are uploads every way in must refuse, with the error each gets.
func badZips(t *testing.T) map[string]struct {
	body []byte
	want func(error) bool
} {
	// A zip of a few hundred bytes stating far more than 50 times that.
	bomb := zipBytes(t, map[string]int{"a": 1 << 20})
	return map[string]struct {
		body []byte
		want func(error) bool
	}{
		"unsafe entry": {zipBytes(t, map[string]int{"../escape": 1}), func(err error) bool { return errors.Is(err, ErrUnsafeEntry) }},
		"oversized":    {bomb, func(err error) bool { return errors.As(err, new(UnpackLimitError)) }},
		"not a zip":    {[]byte("not a zip"), func(err error) bool { return errors.Is(err, ErrNotZip) }},
	}
}

// SPEC 14.5, 14.6: AddSave checks the zip itself, so a caller that is not
// the web upload cannot skip the check; a refused zip leaves no save and no
// temp file.
func TestAddSaveRefusesABadZip(t *testing.T) {
	for name, c := range badZips(t) {
		t.Run(name, func(t *testing.T) {
			m, _ := newTestManager(t)
			id := seedWorld(t, m)
			temp := uploadTempBytes(t, m, id, c.body)
			if err := m.AddSave(id, "new.zip", temp); !c.want(err) {
				t.Fatalf("AddSave = %v", err)
			}
			if _, err := os.Lstat(filepath.Join(m.dirs.Worlds, id, SavesDir, "new.zip")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the save was added: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(m.dirs.Worlds, id, temp)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the temp file was left behind: %v", err)
			}
		})
	}
}

// SPEC 5.5, 14.5, 14.6: ImportSave checks the zip itself; a refused zip
// leaves no world and no temp file.
func TestImportSaveRefusesABadZip(t *testing.T) {
	for name, c := range badZips(t) {
		t.Run(name, func(t *testing.T) {
			m, _ := newTestManager(t)
			temp := worldsTempBytes(t, m, c.body)
			if _, err := m.ImportSave(t.Context(), "Uploaded", "2.0.72", false, "up.zip", temp); !c.want(err) {
				t.Fatalf("ImportSave = %v", err)
			}
			if list, err := m.List(t.Context()); err != nil || len(list) != 0 {
				t.Errorf("worlds after a refused import: %+v %v", list, err)
			}
			noLeftovers(t, m)
		})
	}
}
