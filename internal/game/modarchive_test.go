package game

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 9.12, 9.13: a download whose bytes match the portal's checksum but
// hold a damaged entry is a failed zip. It is refused before the stop: the
// game keeps running and the world, mods folder included, is untouched.
func TestApplyModsRefusesADamagedZipBeforeTheStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Damaged zip")
	r.start(id)
	f := newFetcher()
	dl := r.offer(f, "flib", "0.16.0", "2.1")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("flib_0.16.0/info.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(`{"name":"flib","version":"0.16.0","factorio_version":"2.1"}`))
	lua := []byte("return {}")
	rw, err := zw.CreateRaw(&zip.FileHeader{Name: "flib_0.16.0/data.lua", Method: zip.Store,
		CRC32: crc32.ChecksumIEEE(lua) ^ 1, CompressedSize64: uint64(len(lua)), UncompressedSize64: uint64(len(lua))})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rw.Write(lua)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	// The fake serves these bytes as they are: the checksum matched.
	f.files[dl.Release.FileName] = buf.Bytes()
	r.c.SetModFetcher(f)
	u := r.record(id, true)
	err = r.applyMods(id, r.modOp(id, "install flib", dl))
	if !errors.Is(err, world.ErrModArchive) {
		t.Fatalf("ApplyMods = %v, want ErrModArchive", err)
	}
	u.check("change with a damaged zip")
	if left := r.stagedFiles(); len(left) != 0 {
		t.Errorf("staged files left: %v", left)
	}
	if st := r.c.Status(id); st.State != StateRunning {
		t.Errorf("state %s, want running", st.State)
	}
}
