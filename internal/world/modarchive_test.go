package world

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodInfo = `{"name":"m","version":"1.0.0","factorio_version":"2.0"}`

// archive builds a zip whose info.json is valid, then lets add write the
// other entries.
func archive(t *testing.T, add func(zw *zip.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("m_1.0.0/info.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(goodInfo))
	add(zw)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// entry adds a stored entry with the header as given.
func entry(t *testing.T, zw *zip.Writer, h *zip.FileHeader, body []byte) {
	t.Helper()
	w, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(body)
}

// raw adds an entry whose sizes and checksum are written as given, not
// worked out from the body.
func raw(t *testing.T, zw *zip.Writer, name string, crc uint32, declared uint64, body []byte) {
	t.Helper()
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name: name, Method: zip.Store, CRC32: crc,
		CompressedSize64: uint64(len(body)), UncompressedSize64: declared,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(body)
}

func readZipBytes(t *testing.T, b []byte) (ModInfo, error) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "m.zip")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return ReadModZip(p)
}

// SPEC 9.5, 9.12, 14.5, 14.6: a mod zip about to be installed is checked
// whole, not only its info.json. Each case keeps info.json valid and
// spoils one other entry.
func TestReadModZipChecksEveryEntry(t *testing.T) {
	lua := []byte("return {}")
	cases := map[string]func(zw *zip.Writer){
		"parent path": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/../evil.lua", Method: zip.Store}, lua)
		},
		"absolute path": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "/etc/evil.lua", Method: zip.Store}, lua)
		},
		"backslash": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: `m_1.0.0\..\evil.lua`, Method: zip.Store}, lua)
		},
		"empty part": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0//evil.lua", Method: zip.Store}, lua)
		},
		"dot part": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/./evil.lua", Method: zip.Store}, lua)
		},
		"control character": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/evil\x00.lua", Method: zip.Store}, lua)
		},
		"symlink": func(zw *zip.Writer) {
			h := &zip.FileHeader{Name: "m_1.0.0/link", Method: zip.Store}
			h.SetMode(fs.ModeSymlink | 0o777)
			entry(t, zw, h, []byte("/etc/passwd"))
		},
		"device": func(zw *zip.Writer) {
			h := &zip.FileHeader{Name: "m_1.0.0/dev", Method: zip.Store}
			h.SetMode(fs.ModeDevice | 0o600)
			entry(t, zw, h, nil)
		},
		"declared expansion over the limit": func(zw *zip.Writer) {
			raw(t, zw, "m_1.0.0/huge.bin", crc32.ChecksumIEEE(lua), maxModExpanded+1, lua)
		},
		"damaged entry": func(zw *zip.Writer) {
			raw(t, zw, "m_1.0.0/data.lua", crc32.ChecksumIEEE(lua)^1, uint64(len(lua)), lua)
		},
		// Which of two entries of one name wins differs between tools, so
		// what was checked may not be what the game loads.
		"same name twice": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/info.json", Method: zip.Store}, []byte(goodInfo))
		},
		"names differing only in case": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/data.lua", Method: zip.Store}, lua)
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/Data.lua", Method: zip.Store}, lua)
		},
		"file beside a folder of its name": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/a", Method: zip.Store}, lua)
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/a/", Method: zip.Store}, nil)
		},
		"file used as a folder": func(zw *zip.Writer) {
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/A", Method: zip.Store}, lua)
			entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/a/b.lua", Method: zip.Store}, lua)
		},
	}
	for name, add := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := readZipBytes(t, archive(t, add))
			if !errors.Is(err, ErrModArchive) {
				t.Errorf("got %v, want ErrModArchive", err)
			}
		})
	}
	// The same zip with ordinary entries is accepted.
	info, err := readZipBytes(t, archive(t, func(zw *zip.Writer) {
		entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/", Method: zip.Store}, nil)
		entry(t, zw, &zip.FileHeader{Name: "m_1.0.0/graphics/icon.png", Method: zip.Deflate}, lua)
	}))
	if err != nil || info.Name != "m" {
		t.Errorf("a whole mod zip: %+v, %v", info, err)
	}
}

// An info.json over its limit is refused, not read cut short: a cut that
// lands after the closing brace would still parse.
func TestReadModZipRefusesAnInfoJSONOverItsLimit(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("m_1.0.0/info.json")
	_, _ = w.Write([]byte(goodInfo + strings.Repeat(" ", maxInfoJSON)))
	_ = zw.Close()
	if _, err := readZipBytes(t, buf.Bytes()); err == nil {
		t.Error("an info.json over the limit was read")
	}
}

// A staged zip with a damaged entry is refused when a change is checked,
// before the game would be stopped, and nothing is placed.
func TestCheckModChangeRefusesADamagedStagedZip(t *testing.T) {
	m, id, dir := sharedWorld(t)
	lua := []byte("return {}")
	staged := stageBytes(t, m, archive(t, func(zw *zip.Writer) {
		raw(t, zw, "m_1.0.0/data.lua", crc32.ChecksumIEEE(lua)^1, uint64(len(lua)), lua)
	}))
	if err := m.CheckModChange(id, ModChange{Add: []string{staged}}); !errors.Is(err, ErrModArchive) {
		t.Errorf("CheckModChange = %v, want ErrModArchive", err)
	}
	if exists(filepath.Join(dir, ModsDir, "m_1.0.0.zip")) {
		t.Error("the damaged zip was placed")
	}
}

// Pages that word a refused mod zip test for ErrModZip.
func TestModArchiveErrorIsAModZipError(t *testing.T) {
	if !errors.Is(ErrModArchive, ErrModZip) || errors.Is(ErrModZip, ErrModArchive) {
		t.Error("ErrModArchive must be an ErrModZip, not the other way round")
	}
}
