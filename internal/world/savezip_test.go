package world

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/savefile"
)

// Zip record signatures and sizes (PKWARE APPNOTE 4.3), for building
// crafted zips.
const (
	zipEndLen       = 22
	zip64LocatorSig = 0x07064b50
	zip64LocatorLen = 20
	zip64EndSig     = 0x06064b50
	zip64EndLen     = 56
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

// emptyEntries is a zip of n empty entries; Go's writer states a count past
// 65,535 in the zip64 end record.
func emptyEntries(t *testing.T, n int) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for i := range n {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("e/%06d", i), Method: zip.Store}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// SPEC 14.6: a save zip listing more than savefile.MaxZipEntries entries is
// refused, one at the limit is read as usual, and a normal save passes.
func TestCheckSaveZipEntryLimit(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for name, b := range map[string][]byte{
		"ok.zip":   zipBytes(t, map[string]int{"save/level.dat0": 10}),
		"max.zip":  emptyEntries(t, savefile.MaxZipEntries),
		"over.zip": emptyEntries(t, savefile.MaxZipEntries+1),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ok.zip", "max.zip"} {
		if err := CheckSaveZip(root, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckSaveZip(root, "over.zip"); !errors.Is(err, ErrTooManyEntries) {
		t.Errorf("over.zip: %v, want ErrTooManyEntries", err)
	}
}

// SPEC 14.6: the count is read from the zip64 end record as well, so a
// zip64 archive cannot state its way past the cap.
func TestCheckSaveZipRefusesTooManyEntriesZip64(t *testing.T) {
	good := zipBytes(t, map[string]int{"save/level.dat0": 10})
	end := len(good) - zipEndLen
	dirSize := binary.LittleEndian.Uint32(good[end+12:])
	dirOff := binary.LittleEndian.Uint32(good[end+16:])
	var b bytes.Buffer
	b.Write(good[:end])
	rec64 := make([]byte, zip64EndLen)
	binary.LittleEndian.PutUint32(rec64[0:], zip64EndSig)
	binary.LittleEndian.PutUint64(rec64[4:], zip64EndLen-12)
	binary.LittleEndian.PutUint16(rec64[12:], 45)
	binary.LittleEndian.PutUint16(rec64[14:], 45)
	binary.LittleEndian.PutUint64(rec64[24:], 5_000_000)
	binary.LittleEndian.PutUint64(rec64[32:], 5_000_000)
	binary.LittleEndian.PutUint64(rec64[40:], uint64(dirSize))
	binary.LittleEndian.PutUint64(rec64[48:], uint64(dirOff))
	at := uint64(b.Len()) //nolint:gosec // a length is never negative
	b.Write(rec64)
	loc := make([]byte, zip64LocatorLen)
	binary.LittleEndian.PutUint32(loc[0:], zip64LocatorSig)
	binary.LittleEndian.PutUint64(loc[8:], at)
	binary.LittleEndian.PutUint32(loc[16:], 1)
	b.Write(loc)
	rec := bytes.Clone(good[end:])
	binary.LittleEndian.PutUint16(rec[8:], 0xffff)
	binary.LittleEndian.PutUint16(rec[10:], 0xffff)
	b.Write(rec)

	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := os.WriteFile(filepath.Join(dir, "z64.zip"), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckSaveZip(root, "z64.zip"); !errors.Is(err, ErrTooManyEntries) {
		t.Errorf("a zip64 zip stating 5,000,000 entries: %v, want ErrTooManyEntries", err)
	}
}

// commentedZip is a zip of the given entries, each carrying a comment of
// comment bytes, so its directory is large while its entries are few.
func commentedZip(t *testing.T, names []string, comment int) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	c := strings.Repeat("c", comment)
	for _, name := range names {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Comment: c}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// bigDirNames is enough entry names under prefix for commentedZip with
// 64 KiB comments to pass savefile.MaxZipDirBytes, far below the entry
// limit.
func bigDirNames(prefix string) []string {
	n := savefile.MaxZipDirBytes/(64<<10) + 8
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%s%04d", prefix, i)
	}
	return names
}

// SPEC 14.6: a save zip of few entries whose comments make its directory
// larger than savefile.MaxZipDirBytes is refused before it is read, by
// CheckSaveZip and by an upload.
func TestCheckSaveZipRefusesAHugeDirectoryOfFewEntries(t *testing.T) {
	m, _ := newTestManager(t)
	id, dir := madeWorld(t, m)
	data := commentedZip(t, bigDirNames("save/e"), 0xffff)
	temp := uploadTempBytes(t, m, id, data)
	root, err := m.OpenWorld(id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := CheckSaveZip(root, temp); !errors.Is(err, ErrTooManyEntries) {
		t.Errorf("CheckSaveZip: %v, want ErrTooManyEntries", err)
	}
	if err := m.AddSave(id, "big.zip", temp); !errors.Is(err, ErrTooManyEntries) {
		t.Errorf("AddSave: %v, want ErrTooManyEntries", err)
	}
	assertSavesFolder(t, dir)

	// The same entries with short comments are read as usual.
	small := uploadTempBytes(t, m, id, commentedZip(t, bigDirNames("save/e"), 10))
	if err := m.AddSave(id, "small.zip", small); err != nil {
		t.Errorf("AddSave with short comments: %v", err)
	}
}
