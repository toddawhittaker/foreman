package web

import (
	"bytes"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// SPEC 14.6: the limit is the file's. A file at the limit is taken although
// the multipart framing around it makes the body larger, and a file one byte
// over gets the handler's own refusal, not a cut connection.
func TestReceiveIntoLimitsTheFileNotTheFraming(t *testing.T) {
	dir := t.TempDir()
	root := openRoot(t, dir)
	const limit = 2000

	body, ct := multipartBody(t, "save", "a.zip", bytes.Repeat([]byte("z"), limit))
	if int64(body.Len()) <= limit {
		t.Fatal("the framing adds nothing; the test proves nothing")
	}
	r := uploadRequest(t, body, ct, limit+uploadFraming)
	r.ContentLength = int64(body.Len())
	up, err := receiveFile(r, root, ".", "save", dir, limit)
	if err != nil || up.Size != limit {
		t.Fatalf("a file at the limit: %+v %v", up, err)
	}
	_ = root.Remove(up.Temp)

	// One byte over, with a body well inside the route's allowance.
	body, ct = multipartBody(t, "save", "a.zip", bytes.Repeat([]byte("z"), limit+1))
	r = uploadRequest(t, body, ct, limit+uploadFraming)
	r.ContentLength = int64(body.Len())
	_, err = receiveFile(r, root, ".", "save", dir, limit)
	var ue uploadError
	if !errors.As(err, &ue) || ue.msg.Key != "worlds.upload.too_large" {
		t.Errorf("a file one byte over: %v", err)
	}
	if got := dirNames(t, dir); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}

	// A declared body past the file and its framing is refused unread.
	body, ct = multipartBody(t, "save", "a.zip", []byte("z"))
	r = uploadRequest(t, body, ct, limit+uploadFraming)
	r.ContentLength = limit + uploadFraming + 1
	if _, err := receiveFile(r, root, ".", "save", dir, limit); !errors.As(err, &ue) || ue.msg.Key != "worlds.upload.too_large" {
		t.Errorf("declared too big: %v", err)
	}
}

// SPEC 9.6, 14.6: through the real route, a mod-settings.dat of exactly the
// limit reaches the change, and one byte more gets the tab's own refusal
// that names the limit, not a cut connection.
func TestModSettingsUploadAtTheLimit(t *testing.T) {
	g := newModsRig(t, true)
	id := g.world20("Base", "alpha_1.0.0")
	_, tab := g.getStatus(modsPath(id))
	fp := regexp.MustCompile(`name="fingerprint" value="([^"]+)"`).FindStringSubmatch(tab)
	if fp == nil {
		t.Fatal("no fingerprint on the tab")
	}
	over := g.postMultipart(modsPath(id)+"/mod-settings.dat", [][2]string{{"fingerprint", fp[1]}}, "settings", "mod-settings.dat",
		bytes.Repeat([]byte{2}, MaxSettingsUpload+1))
	if over.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(over.body, "larger than the limit of 4 MB") {
		t.Errorf("one byte over: %d", over.StatusCode)
	}
	at := g.postMultipart(modsPath(id)+"/mod-settings.dat", [][2]string{{"fingerprint", fp[1]}}, "settings", "mod-settings.dat",
		bytes.Repeat([]byte{2}, MaxSettingsUpload))
	g.wantRedirectTo(PathServerResult, at)
}
