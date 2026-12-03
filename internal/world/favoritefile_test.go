package world

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/savefile"
)

// exportedFavorite makes a favorite with every settings file and mods, and
// returns its export.
func exportedFavorite(t *testing.T) (*Favorites, string, []byte) {
	t.Helper()
	ctx := context.Background()
	f, m := newTestFavorites(t)
	id, err := m.Generate(ctx, NewWorld{Name: "Source", GameVersion: "2.0.77", SpaceAge: true, Preset: "rich-resources",
		MapGenSettings: []byte(`{"width":0}`), MapSettings: []byte(`{"pollution":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	writeWorldFile(t, m, id, filepath.Join(ConfigDir, ServerSettingsFile), []byte(secretSettings))
	writeWorldFile(t, m, id, filepath.Join(ModsDir, ModSettingsFile), []byte("modsettings-bytes"))
	writeWorldFile(t, m, id, filepath.Join(ModsDir, "Krastorio2_1.3.24.zip"), modZip(t, "Krastorio2_1.3.24",
		`{"name":"Krastorio2","version":"1.3.24","factorio_version":"2.0","title":"Krastorio 2"}`))
	favID, err := f.Make(ctx, id, "Big base")
	if err != nil {
		t.Fatal(err)
	}
	_, data, err := f.Export(favID)
	if err != nil {
		t.Fatal(err)
	}
	return f, favID, data
}

// zipOf builds a zip from name and content pairs.
func zipOf(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const goodFormat = `{"format_version":1}`

func goodDesc(extra string) string {
	return `{"name":"Shared","created_at":"2026-11-15T00:00:00Z","source_world":"W","game_version":"2.0.77","space_age":false,` +
		`"has_map_settings":false,"mods":[{"name":"flib","version":"0.12.9"}],"left_out":[],"format_version":1` + extra + `}`
}

func TestFavoriteExportImportRoundTrip(t *testing.T) {
	f, favID, data := exportedFavorite(t)
	if bytes.Contains(data, []byte("hunter2")) {
		t.Fatal("the export holds a secret")
	}
	// The same Foreman refuses the clash; another one takes the file.
	if _, err := f.Import(context.Background(), data); !errors.Is(err, ErrFavoriteNameTaken) {
		t.Fatalf("import over its own name: %v, want ErrFavoriteNameTaken", err)
	}
	other, _ := newTestFavorites(t)
	newID, err := other.Import(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	want, wantFiles, _ := f.Get(favID)
	if want.Mods[0].Title != "Krastorio 2" {
		t.Fatalf("the favorite kept title %q, want the mod's", want.Mods[0].Title)
	}
	got, gotFiles, err := other.Get(newID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != want.Name || got.GameVersion != want.GameVersion || !got.SpaceAge || got.Preset != want.Preset ||
		len(got.Mods) != 1 || got.Mods[0] != want.Mods[0] || got.SourceWorld != "" {
		t.Errorf("imported %+v, want %+v", got, want)
	}
	if !bytes.Equal(gotFiles.MapGenSettings, wantFiles.MapGenSettings) || !bytes.Equal(gotFiles.MapSettings, wantFiles.MapSettings) ||
		!bytes.Equal(gotFiles.ServerSettings, wantFiles.ServerSettings) || string(gotFiles.ModSettings) != "modsettings-bytes" {
		t.Errorf("imported files differ: %+v", gotFiles)
	}
}

func TestFavoriteImportTakesUnknownModsAndVersions(t *testing.T) {
	f, _ := newTestFavorites(t)
	data := zipOf(t, [2]string{FavoriteFormatFile, goodFormat},
		[2]string{FavoriteFile, strings.Replace(goodDesc(""), "2.0.77", "9.9.99", 1)})
	if _, err := f.Import(context.Background(), data); err != nil {
		t.Fatalf("a version this Foreman lacks is refused: %v", err)
	}
}

func TestFavoriteImportRefusals(t *testing.T) {
	big := bytes.Repeat([]byte{0}, MaxFavoriteUpload+1)
	symlink := func() []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range [][2]string{{FavoriteFormatFile, goodFormat}, {FavoriteFile, goodDesc("")}} {
			w, _ := zw.Create(e[0])
			_, _ = w.Write([]byte(e[1]))
		}
		h := &zip.FileHeader{Name: MapSettingsFile}
		h.SetMode(fs.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		_, _ = w.Write([]byte("/etc/passwd"))
		_ = zw.Close()
		return buf.Bytes()
	}
	tests := map[string][]byte{
		"oversize":           big,
		"not a zip":          []byte("hello"),
		"no format file":     zipOf(t, [2]string{FavoriteFile, goodDesc("")}),
		"bad format version": zipOf(t, [2]string{FavoriteFormatFile, `{"format_version":2}`}, [2]string{FavoriteFile, goodDesc("")}),
		"format extra field": zipOf(t, [2]string{FavoriteFormatFile, `{"format_version":1,"x":1}`}, [2]string{FavoriteFile, goodDesc("")}),
		"traversal":          zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{"../map-settings.json", "{}"}),
		"folder entry":       zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{"x/" + FavoriteFile, goodDesc("")}),
		"unlisted entry":     zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{"run.sh", "x"}),
		"duplicate entry":    zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{FavoriteFile, goodDesc("")}),
		"symlink entry":      symlink(),
		"unknown field":      zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc(`,"extra":true`)}),
		"bad mod name":       zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, strings.Replace(goodDesc(""), `"flib"`, `"../flib"`, 1)}),
		"bad mod version":    zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, strings.Replace(goodDesc(""), "0.12.9", "1;rm", 1)}),
		"bad title":          zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, strings.Replace(goodDesc(""), `"0.12.9"`, `"0.12.9","title":"a\u0007b"`, 1)}),
		"bad game version":   zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, strings.Replace(goodDesc(""), "2.0.77", "latest", 1)}),
		"bad settings JSON":  zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{MapSettingsFile, "{"}),
		"null map settings":  zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{MapSettingsFile, "null"}),
		"list map gen":       zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{MapGenSettingsFile, "[1]"}),
		"string server":      zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{ServerSettingsFile, `"x"`}),
		"entry too big":      zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}, [2]string{ServerSettingsFile, `"` + strings.Repeat("a", maxConfigFile) + `"`}),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			f, _ := newTestFavorites(t)
			if _, err := f.Import(context.Background(), data); !errors.Is(err, ErrFavoriteFileBad) {
				t.Fatalf("got %v, want ErrFavoriteFileBad", err)
			}
			entries, err := os.ReadDir(f.dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("a refused import left %d entries", len(entries))
			}
		})
	}
}

func TestFavoriteImportStripsPlantedSecret(t *testing.T) {
	f, _ := newTestFavorites(t)
	data := zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")},
		[2]string{ServerSettingsFile, secretSettings})
	id, err := f.Import(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(allBytes(t, filepath.Join(f.dir, id)), []byte("hunter2")) {
		t.Error("an imported secret was kept")
	}
}

func TestFavoriteImportIsDatedNowWithNoSource(t *testing.T) {
	f, _ := newTestFavorites(t)
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	f.now = func() time.Time { return at }
	id, err := f.Import(context.Background(), zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")}))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := f.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(at) || got.SourceWorld != "" {
		t.Errorf("imported created %v from %q, want %v and no source", got.CreatedAt, got.SourceWorld, at)
	}
}

// SPEC 6.11: an import reserves what it writes, which a compressed file can
// make far larger than the upload itself.
func TestFavoriteImportReservesWhatItWrites(t *testing.T) {
	f, _ := newTestFavorites(t)
	data := zipOf(t, [2]string{FavoriteFormatFile, goodFormat}, [2]string{FavoriteFile, goodDesc("")},
		[2]string{ModSettingsFile, strings.Repeat("a", 4<<20)})
	if len(data) > 64<<10 {
		t.Fatalf("the zip is %d bytes; the test needs it small", len(data))
	}
	t.Cleanup(SetFreeBytesForTest(SpaceReserve + 1<<20))
	if _, err := f.Import(context.Background(), data); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("4 MiB unpacked into 1 MiB free: got %v, want ErrNoSpace", err)
	}
	if entries, err := os.ReadDir(f.dir); err != nil || len(entries) != 0 {
		t.Errorf("favorites folder holds %v (err %v), want nothing", entries, err)
	}
}

// SPEC 14.6: a favorite file whose directory is far larger than its few
// files need is refused before it is read; the same file with short
// comments is imported.
func TestFavoriteImportRefusesAHugeDirectory(t *testing.T) {
	build := func(comment int) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range [][2]string{{FavoriteFormatFile, goodFormat}, {FavoriteFile, goodDesc("")}} {
			w, err := zw.CreateHeader(&zip.FileHeader{Name: e[0], Method: zip.Deflate, Comment: strings.Repeat("c", comment)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(e[1])); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	f, _ := newTestFavorites(t)
	if _, err := f.Import(context.Background(), build(0xffff)); !errors.Is(err, ErrFavoriteFileBad) {
		t.Fatalf("long comments: %v, want ErrFavoriteFileBad", err)
	}
	if _, err := f.Import(context.Background(), build(10)); err != nil {
		t.Fatalf("short comments: %v", err)
	}
}

// SPEC 14.6: a favorite file listing more entries than a favorite can hold
// is refused before its directory is built.
func TestFavoriteZipEntryLimit(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i <= maxFavoriteZipEntries; i++ {
		if _, err := zw.Create(FavoriteFile); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if !savefile.DirOver(bytes.NewReader(buf.Bytes()), int64(buf.Len()), maxFavoriteZipEntries, maxFavoriteZipDirBytes) {
		t.Fatal("the directory check passed a favorite of too many entries")
	}
	f, _ := newTestFavorites(t)
	if _, err := f.Import(context.Background(), buf.Bytes()); !errors.Is(err, ErrFavoriteFileBad) {
		t.Fatalf("got %v, want ErrFavoriteFileBad", err)
	}
}
