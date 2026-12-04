package web

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// countDecodes counts the full decodes of preview pictures for the test.
func countDecodes(t *testing.T) *int {
	t.Helper()
	n := 0
	prev := decodePreview
	decodePreview = func(r io.Reader) (image.Image, error) {
		n++
		return prev(r)
	}
	t.Cleanup(func() { decodePreview = prev })
	return &n
}

// webPNGDeclaring is a one-pixel PNG whose header says it is w by h pixels.
func webPNGDeclaring(t *testing.T, w, h uint32) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	out := b.Bytes()
	binary.BigEndian.PutUint32(out[16:], w)
	binary.BigEndian.PutUint32(out[20:], h)
	binary.BigEndian.PutUint32(out[29:], crc32.ChecksumIEEE(out[12:29]))
	return out
}

// SPEC 5.6, 14.6: the one-color check decodes a new picture once, when it
// is kept; a preview served again from the store reuses the answer.
func TestPreviewOneColorIsWorkedOutOnce(t *testing.T) {
	decodes := countDecodes(t)
	st := newPreviewStore(func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) })
	tok, err := st.add(1, testKey("k"), "", "1", []game.PNG{{Planet: "nauvis", Data: solidPNG(t, 64, false)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if !st.oneColor(tok, 1, "nauvis") {
			t.Fatal("a one-color picture is not noted")
		}
	}
	if *decodes != 1 {
		t.Errorf("%d decodes, want 1", *decodes)
	}
}

// SPEC 14.1, 14.6: a picture whose header claims more pixels than the
// largest preview is never fully decoded in Foreman's process.
func TestPreviewOneColorSkipsAnOversizedPicture(t *testing.T) {
	decodes := countDecodes(t)
	st := newPreviewStore(func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) })
	tok, err := st.add(1, testKey("k"), "", "1", []game.PNG{{Planet: "nauvis", Data: webPNGDeclaring(t, 100000, 100000)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.oneColor(tok, 1, "nauvis") || *decodes != 0 {
		t.Errorf("an oversized picture was decoded %d times", *decodes)
	}
}
