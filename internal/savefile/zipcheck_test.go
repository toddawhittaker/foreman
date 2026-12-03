package savefile

import (
	"archive/zip"
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// manyEntries is a zip of n empty entries, each with a comment of
// commentLen bytes.
func manyEntries(t *testing.T, n, commentLen int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	comment := strings.Repeat("c", commentLen)
	for i := range n {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: "s/" + strconv.Itoa(i), Method: zip.Store, Comment: comment}); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// SPEC 14.6: a save whose zip directory is over the entry count or the
// header bytes is refused before zip.NewReader builds it, by both readers.
func TestReadersRefuseAnOverBudgetDirectory(t *testing.T) {
	cases := map[string][]byte{
		"entries": manyEntries(t, MaxZipEntries+1, 0),
		"bytes":   manyEntries(t, MaxZipDirBytes/60000+1, 60000),
	}
	for name, data := range cases {
		r := bytes.NewReader(data)
		if _, err := Read(r, int64(len(data))); !errors.Is(err, ErrZipTooBig) || !errors.Is(err, ErrNotZip) {
			t.Errorf("%s: Read: %v, want ErrZipTooBig matching ErrNotZip", name, err)
		}
		if _, err := ExchangeString(r, int64(len(data))); !errors.Is(err, ErrZipTooBig) {
			t.Errorf("%s: ExchangeString: %v, want ErrZipTooBig", name, err)
		}
	}
}

// A directory at the limits is not over them.
func TestDirOverAtTheLimits(t *testing.T) {
	data := manyEntries(t, 100, 10)
	r := bytes.NewReader(data)
	if DirOver(r, int64(len(data)), 100, 1<<20) {
		t.Error("100 entries over a limit of 100")
	}
	if !DirOver(r, int64(len(data)), 99, 1<<20) {
		t.Error("100 entries not over a limit of 99")
	}
	if !DirOver(r, int64(len(data)), 100, 1000) {
		t.Error("100 headers not over 1000 bytes")
	}
	if err := CheckZipDir(r, int64(len(data))); err != nil {
		t.Errorf("a small zip: %v", err)
	}
}
