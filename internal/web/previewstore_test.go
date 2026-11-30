package web

import (
	"strconv"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 5.6, 14.3: the star map file counts against the 160 MiB the store
// holds, as the pictures do, so a star map set on a full store drops the
// oldest other preview instead of growing past the limit.
func TestPreviewStoreStarMapCountsAgainstTheLimit(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	st := newPreviewStore(func() time.Time { return now })
	pic := make([]byte, game.MaxPreviewPNG)
	full := maxPreviewBytes/game.MaxPreviewPNG - 1
	var older []game.PNG
	for i := range full {
		older = append(older, game.PNG{Planet: "p" + strconv.Itoa(i), Data: pic})
	}
	if _, err := st.add(1, testKey("k"), "", "1", older, nil); err != nil {
		t.Fatal(err)
	}
	const newest = int64(2)
	tok, err := st.add(newest, testKey("k"), "", "1", []game.PNG{{Planet: "nauvis", Data: pic}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.totalLocked() != maxPreviewBytes {
		t.Fatalf("the store holds %d bytes, want it full", st.totalLocked())
	}
	for _, size := range []int{1 << 10, 1 << 20, 2 << 20} {
		st.setStarMap(newest, tok, make([]byte, size))
		if total := st.totalLocked(); total > maxPreviewBytes {
			t.Fatalf("a %d-byte star map left %d bytes held, over %d", size, total, maxPreviewBytes)
		}
		if e, ok := st.entry(tok, newest); !ok || len(e.starmap) != size {
			t.Fatalf("the %d-byte star map was not kept with its preview", size)
		}
	}
	if _, ok := st.get(tok, newest, "nauvis"); !ok {
		t.Error("the star map's own preview was dropped")
	}
}

// SPEC 5.6, 14.3: a star map file over its own limit is not kept, and the
// one the preview had goes, so the preview never offers a file it lacks.
func TestPreviewStoreRefusesAStarMapOverItsLimit(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	st := newPreviewStore(func() time.Time { return now })
	tok, err := st.add(1, testKey("k"), "", "1", onePNG("nauvis"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !st.setStarMap(1, tok, []byte("<svg/>")) {
		t.Fatal("a small star map was not kept")
	}
	before := st.totalLocked()
	if st.setStarMap(1, tok, make([]byte, maxStarMapBytes+1)) {
		t.Error("a star map over its limit was kept")
	}
	if e, _ := st.entry(tok, 1); e.starmap != nil || st.totalLocked() != before-len("<svg/>") {
		t.Errorf("star map %d bytes, %d held", len(e.starmap), st.totalLocked())
	}
	if st.setStarMap(2, tok, []byte("<svg/>")) {
		t.Error("a star map was kept for another user's token")
	}
}

// SPEC 5.6, 14.3: a preview that grows becomes the newest, so a star map
// set on the oldest preview of a full store drops another user's instead.
func TestPreviewStoreStarMapKeepsItsOwnPreview(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	st := newPreviewStore(func() time.Time { return now })
	pic := make([]byte, game.MaxPreviewPNG)
	tok, err := st.add(1, testKey("k"), "", "1", []game.PNG{{Planet: "nauvis", Data: pic}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rest []game.PNG
	for i := range maxPreviewBytes/game.MaxPreviewPNG - 1 {
		rest = append(rest, game.PNG{Planet: "p" + strconv.Itoa(i), Data: pic})
	}
	if _, err := st.add(2, testKey("k"), "", "1", rest, nil); err != nil {
		t.Fatal(err)
	}
	if !st.setStarMap(1, tok, []byte("<svg/>")) {
		t.Fatal("the star map was not kept")
	}
	if _, ok := st.get(tok, 1, "nauvis"); !ok {
		t.Error("the star map's own preview was dropped")
	}
	if total := st.totalLocked(); total > maxPreviewBytes {
		t.Errorf("%d bytes held, over %d", total, maxPreviewBytes)
	}
}
