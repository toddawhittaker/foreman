package web

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

func multipartBody(t *testing.T, field, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if err := mw.WriteField("note", "ignored"); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &b, mw.FormDataContentType()
}

func uploadRequest(t *testing.T, body *bytes.Buffer, ct string, limit int64) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/up", body)
	r.Header.Set("Content-Type", ct)
	r.Body = http.MaxBytesReader(httptest.NewRecorder(), r.Body, limit)
	return r
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestReceiveFileStreamsToTempBesideDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "saves"), 0o750); err != nil {
		t.Fatal(err)
	}
	root := openRoot(t, dir)
	content := bytes.Repeat([]byte("z"), 5000)
	body, ct := multipartBody(t, "save", `C:\games\my save.zip`, content)

	up, err := receiveFile(uploadRequest(t, body, ct, 1<<20), root, "saves", "save", dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if up.FileName != "my save.zip" || up.Size != 5000 || filepath.Dir(up.Temp) != "saves" ||
		!strings.HasPrefix(filepath.Base(up.Temp), world.PrefixPartial) {
		t.Fatalf("uploaded %+v", up)
	}
	info, err := os.Stat(filepath.Join(dir, up.Temp))
	if err != nil || info.Mode().Perm() != world.FileMode || info.Size() != 5000 {
		t.Fatalf("temp file: %v %v", info, err)
	}
	if err := world.Commit(root, up.Temp, "saves/my save.zip"); err != nil {
		t.Fatal(err)
	}
	if got := dirNames(t, filepath.Join(dir, "saves")); len(got) != 1 || got[0] != "my save.zip" {
		t.Errorf("saves: %v", got)
	}
}

// SPEC 6.11: an upload with no declared length is refused before the
// free-space check, even on a route that forgot guardUpload.
func TestReceiveFileRefusesBodyWithNoDeclaredLength(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)
	body, ct := multipartBody(t, "save", "a.zip", []byte("zip"))
	r := uploadRequest(t, body, ct, 1<<20)
	r.ContentLength = -1 // chunked

	_, err := receiveFile(r, root, ".", "save", dir, 1<<20)
	var ue uploadError
	if !errors.As(err, &ue) || ue.msg.Key != "worlds.upload.no_length" {
		t.Fatalf("no length: want the no_length refusal, got %v", err)
	}
	if got := dirNames(t, dir); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
}

func TestReceiveFileRefusals(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)

	// Over the limit while streaming: nothing is left behind.
	body, ct := multipartBody(t, "save", "a.zip", bytes.Repeat([]byte("z"), 3000))
	r := uploadRequest(t, body, ct, 2000)
	r.ContentLength = 1000 // the declared length understates the body
	_, err := receiveFile(r, root, ".", "save", dir, 2000)
	var ue uploadError
	if !errors.As(err, &ue) || ue.msg.Key != "worlds.upload.too_large" {
		t.Errorf("over limit: %v", err)
	}
	if got := dirNames(t, dir); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}

	// A declared length over the limit is refused before reading.
	body, ct = multipartBody(t, "save", "a.zip", []byte("z"))
	r = uploadRequest(t, body, ct, 1<<20)
	r.ContentLength = 1 << 21
	if _, err := receiveFile(r, root, ".", "save", dir, 1<<20); !errors.As(err, &ue) {
		t.Errorf("declared too big: %v", err)
	}

	// A declared length over the free space is refused up front.
	body, ct = multipartBody(t, "save", "a.zip", []byte("z"))
	r = uploadRequest(t, body, ct, 1<<62)
	r.ContentLength = 1 << 61
	if _, err := receiveFile(r, root, ".", "save", dir, 1<<62); !errors.Is(err, world.ErrNoSpace) {
		t.Errorf("no space: %v", err)
	}

	// No file in the expected field.
	body, ct = multipartBody(t, "other", "a.zip", []byte("z"))
	if _, err := receiveFile(uploadRequest(t, body, ct, 1<<20), root, ".", "save", dir, 1<<20); !errors.As(err, &ue) {
		t.Errorf("missing field: %v", err)
	}
	// Not multipart at all.
	r = httptest.NewRequest(http.MethodPost, "/up", strings.NewReader("a=b"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := receiveFile(r, root, ".", "save", dir, 1<<20); !errors.As(err, &ue) {
		t.Errorf("not multipart: %v", err)
	}
	if got := dirNames(t, dir); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
}
