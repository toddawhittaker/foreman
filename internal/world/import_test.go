package world

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func write(t *testing.T, p, body string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// tree lists every path under dir with its mode, size and modification time.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, fmt.Sprintf("%s %v %d %s", rel, info.Mode(), info.Size(), info.ModTime().UTC().Format(time.RFC3339Nano)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func linkCount(t *testing.T, p string) uint64 {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Nlink
}

func assertNoStaging(t *testing.T, m *Manager) {
	t.Helper()
	entries, _ := os.ReadDir(m.dirs.Worlds)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("left behind %s", e.Name())
		}
	}
}

func seedInbox(t *testing.T, m *Manager) string {
	t.Helper()
	src := filepath.Join(m.dirs.Imports, "saves-2025")
	old := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	write(t, filepath.Join(src, "base.zip"), "save-one", old)
	write(t, filepath.Join(src, "later.zip"), "save-two!", old.Add(time.Hour))
	write(t, filepath.Join(src, "notes.txt"), "not a save", old)
	write(t, filepath.Join(src, ".hidden.zip"), "x", old)
	write(t, filepath.Join(src, "half.tmp.zip"), "partial", old.Add(2*time.Hour))
	write(t, filepath.Join(src, "old", "nested.zip"), "nested", old)
	write(t, filepath.Join(src, "mods", "mod-list.json"), "{}", old)
	write(t, filepath.Join(src, "mods", "sub", "a.zip"), "mod", old)
	outside := filepath.Join(t.TempDir(), "secret.zip")
	write(t, outside, "secret", old)
	if err := os.Symlink(outside, filepath.Join(src, "link.zip")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(src, "mods", "link.zip")); err != nil {
		t.Fatal(err)
	}
	return src
}

// SPEC 5.5: startup and import leave an existing inbox's contents and
// permissions alone, whether the operator makes it writable or read-only.
func TestNewManagerPreservesExistingInbox(t *testing.T) {
	for _, perm := range []fs.FileMode{0o555, 0o750} {
		t.Run(perm.String(), func(t *testing.T) {
			m, active := newTestManager(t)
			seedInbox(t, m)
			if err := os.Chmod(m.dirs.Imports, perm); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(m.dirs.Imports, DirMode) })
			before := tree(t, m.dirs.Imports)
			restarted, err := NewManager(m.dirs, active, nil)
			if err != nil {
				t.Fatal(err)
			}
			folders, err := restarted.Inbox(context.Background())
			if err != nil || len(folders) != 1 {
				t.Fatalf("inbox: %v, %v", folders, err)
			}
			id, err := restarted.ImportFolder(context.Background(), folders[0].Name, "Old game", "2.0.72", true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(m.dirs.Worlds, id, SavesDir, "base.zip")) //nolint:gosec // a test temp file
			if err != nil || string(got) != "save-one" {
				t.Fatalf("copied save: %q, %v", got, err)
			}
			if after := tree(t, m.dirs.Imports); !slices.Equal(before, after) {
				t.Errorf("inbox changed:\nbefore %v\nafter %v", before, after)
			}
		})
	}
}

func TestImportFolderCopiesSavesAndModsAndLeavesSourceAlone(t *testing.T) {
	m, active := newTestManager(t)
	src := seedInbox(t, m)
	before := tree(t, src)

	id, err := m.ImportFolder(context.Background(), "saves-2025", "Old game", "2.0.72", true)
	if err != nil {
		t.Fatal(err)
	}
	if active.id != id {
		t.Errorf("first world not active: %q", active.id)
	}
	if after := tree(t, src); !slices.Equal(before, after) {
		t.Errorf("source changed:\nbefore %v\nafter  %v", before, after)
	}

	w := filepath.Join(m.dirs.Worlds, id)
	for p, body := range map[string]string{
		"saves/base.zip":     "save-one",
		"saves/later.zip":    "save-two!",
		"mods/mod-list.json": "{}",
		"mods/sub/a.zip":     "mod",
	} {
		got, err := os.ReadFile(filepath.Join(w, p)) //nolint:gosec // a test temp file
		if err != nil || string(got) != body {
			t.Errorf("%s: %q, %v", p, got, err)
			continue
		}
		if mode(t, filepath.Join(w, p)) != FileMode {
			t.Errorf("%s mode %v", p, mode(t, filepath.Join(w, p)))
		}
		// A copy, never a hardlink.
		if n := linkCount(t, filepath.Join(w, p)); n != 1 {
			t.Errorf("%s has %d links", p, n)
		}
	}
	if mode(t, filepath.Join(w, "mods", "sub")) != DirMode {
		t.Errorf("mods/sub mode %v", mode(t, filepath.Join(w, "mods", "sub")))
	}
	for _, p := range []string{"saves/notes.txt", "saves/.hidden.zip", "saves/half.tmp.zip", "saves/link.zip", "mods/link.zip", "saves/nested.zip", "saves/old"} {
		if _, err := os.Lstat(filepath.Join(w, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s should not be copied: %v", p, err)
		}
	}
	info, _ := os.Stat(filepath.Join(w, "saves", "later.zip"))
	if want := time.Date(2025, 6, 1, 13, 0, 0, 0, time.UTC); !info.ModTime().Equal(want) {
		t.Errorf("modification time not kept: %v", info.ModTime())
	}
	list, _ := m.List(context.Background())
	if len(list) != 1 || list[0].Name != "Old game" || list[0].GameVersion != "2.0.72" || !list[0].SpaceAge {
		t.Errorf("list %+v", list)
	}
	assertNoStaging(t, m)
}

func TestImportFolderRefusals(t *testing.T) {
	m, _ := newTestManager(t)
	seedInbox(t, m)
	write(t, filepath.Join(m.dirs.Imports, "empty", "readme.txt"), "x", t0)
	write(t, filepath.Join(m.dirs.Imports, ".hidden", "a.zip"), "x", t0)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "a.zip"), "x", t0)
	if err := os.Symlink(outside, filepath.Join(m.dirs.Imports, "escape")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Create(ctx, "Taken", "2.0.72", false); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		folder, name, version string
		want                  error
	}{
		{"saves-2025", "Good", "2.0", ErrBadGameVersion},
		{"saves-2025", "Good", "2.2.0", ErrBadGameVersion},
		{"saves-2025", "Good", "0.17.79", ErrBadGameVersion},
		{"saves-2025", "Good", "3.0.1", ErrBadGameVersion},
		{"saves-2025", "  ", "2.0.72", ErrNameEmpty},
		{"saves-2025", "TAKEN", "2.0.72", ErrNameTaken},
		{"empty", "Good", "2.0.72", ErrNoSaves},
		{"missing", "Good", "2.0.72", ErrNoFolder},
		{"../import/saves-2025", "Good", "2.0.72", ErrNoFolder},
		{"escape", "Good", "2.0.72", ErrNoFolder},
		{".hidden", "Good", "2.0.72", ErrNoFolder},
	} {
		if _, err := m.ImportFolder(ctx, c.folder, c.name, c.version, false); !errors.Is(err, c.want) {
			t.Errorf("%q %q %q: got %v, want %v", c.folder, c.name, c.version, err, c.want)
		}
	}
	if list, _ := m.List(ctx); len(list) != 1 {
		t.Errorf("refusals made worlds: %+v", list)
	}
	assertNoStaging(t, m)
}

func TestImportFolderRefusesWhenDiskTooFull(t *testing.T) {
	m, _ := newTestManager(t)
	src := filepath.Join(m.dirs.Imports, "huge")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(src, "huge.zip")) //nolint:gosec // a test temp file
	if err != nil {
		t.Fatal(err)
	}
	// Sparse: a stated size far beyond any test disk, using no space.
	if err := f.Truncate(1 << 60); err != nil {
		t.Skip("filesystem cannot hold a sparse file:", err)
	}
	_ = f.Close()
	if _, err := m.ImportFolder(context.Background(), "huge", "Huge", "2.0.72", false); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("got %v, want ErrNoSpace", err)
	}
	assertNoStaging(t, m)
}

func TestInboxListsRealFoldersOnly(t *testing.T) {
	m, _ := newTestManager(t)
	seedInbox(t, m)
	write(t, filepath.Join(m.dirs.Imports, ".partial", "a.zip"), "x", t0)
	write(t, filepath.Join(m.dirs.Imports, "loose.zip"), "x", t0)
	if err := os.Symlink(t.TempDir(), filepath.Join(m.dirs.Imports, "escape")); err != nil {
		t.Fatal(err)
	}
	got, err := m.Inbox(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 1 {
		n := got[0].Newest
		if n.path != "later.zip" || n.size != 9 || !n.mtime.Equal(time.Date(2025, 6, 1, 13, 0, 0, 0, time.UTC)) {
			t.Errorf("newest save = %+v, want later.zip", n)
		}
		got[0].Newest = importFile{}
	}
	want := []InboxFolder{{Name: "saves-2025", Saves: 2, HasMods: true, Bytes: 8 + 9 + 2 + 3}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBadGameVersionNamesTheSupportedLines(t *testing.T) {
	for _, line := range []string{"1.1", "2.0", "2.1"} {
		if !strings.Contains(ErrBadGameVersion.Error(), line) {
			t.Errorf("%q does not name line %s", ErrBadGameVersion, line)
		}
	}
}

func TestImportRefusesAnUnsupportedLineBeforeAnyWork(t *testing.T) {
	m, _ := newTestManager(t)
	seedInbox(t, m)
	if _, err := m.ImportFolder(context.Background(), "saves-2025", "New line", "2.2.1", false); !errors.Is(err, ErrBadGameVersion) {
		t.Fatalf("folder import: got %v", err)
	}
	if _, err := m.ImportSave(context.Background(), "New line", "2.2.1", false, "a.zip", PrefixPartial+"x"); !errors.Is(err, ErrBadGameVersion) {
		t.Fatalf("upload import: got %v", err)
	}
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Errorf("refusal made a world: %+v", list)
	}
	assertNoStaging(t, m)
}

func TestValidNames(t *testing.T) {
	for v, ok := range map[string]bool{"2.0.72": true, "1.1.110": true, "2.0": false, "v2.0.72": false, "2.0.72 ": false, "": false} {
		if ValidGameVersion(v) != ok {
			t.Errorf("ValidGameVersion(%q) != %v", v, ok)
		}
	}
	for n, ok := range map[string]bool{"a.zip": true, ".a.zip": false, ".zip": false, "a/b.zip": false, `a\b.zip`: false, "a.txt": false, "..": false} {
		if ValidSaveName(n) != ok {
			t.Errorf("ValidSaveName(%q) != %v", n, ok)
		}
	}
}

func TestRename(t *testing.T) {
	m, _ := newTestManager(t)
	ctx := context.Background()
	id, _ := m.Create(ctx, "First", "2.0.72", false)
	if _, err := m.Create(ctx, "Second", "2.0.72", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Rename(ctx, id, "  New name "); err != nil {
		t.Fatal(err)
	}
	// Changing only the case of its own name is allowed.
	if err := m.Rename(ctx, id, "NEW NAME"); err != nil {
		t.Fatal(err)
	}
	list, _ := m.List(ctx)
	if list[0].ID != id || list[0].Name != "NEW NAME" {
		t.Errorf("id or name wrong: %+v", list[0])
	}
	if err := m.Rename(ctx, id, "second"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate: %v", err)
	}
	if err := m.Rename(ctx, id, " "); !errors.Is(err, ErrNameEmpty) {
		t.Errorf("blank: %v", err)
	}
	unlock, _ := m.Lock(id)
	if err := m.Rename(ctx, id, "Busy"); !errors.Is(err, ErrBusy) {
		t.Errorf("locked: %v", err)
	}
	unlock()
	if err := m.Rename(ctx, "missing", "X"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}

	// A world a newer Foreman wrote is not changed.
	w := filepath.Join(m.dirs.Worlds, id, MetaFile)
	if err := os.WriteFile(w, []byte(`{"format_version":9,"name":"Future","created_at":"2026-11-01T10:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Rename(ctx, id, "Changed"); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("newer: %v", err)
	}
	b, _ := os.ReadFile(w) //nolint:gosec // a test temp file
	if !strings.Contains(string(b), `"Future"`) {
		t.Errorf("newer world.json changed: %s", b)
	}
}

// seedServerLayout writes a folder in the Factorio server's own layout.
func seedServerLayout(t *testing.T, m *Manager) string {
	t.Helper()
	src := filepath.Join(m.dirs.Imports, "server")
	old := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	write(t, filepath.Join(src, "saves", "a.zip"), "save-a", old)
	write(t, filepath.Join(src, "saves", "b.zip"), "save-b", old.Add(time.Hour))
	write(t, filepath.Join(src, "saves", "notes.txt"), "not a save", old)
	write(t, filepath.Join(src, "saves", "deep", "c.zip"), "nested", old)
	write(t, filepath.Join(src, "mods", "mod-list.json"), "{}", old)
	for _, f := range ConfigFiles {
		write(t, filepath.Join(src, "config", f), "body of "+f, old)
	}
	write(t, filepath.Join(src, "config", "rconpw"), "hunter2", old)
	write(t, filepath.Join(src, "config", "config.ini"), "[path]", old)
	write(t, filepath.Join(src, "config", "mapexchangestring.txt"), ">>>x<<<", old)
	return src
}

func TestImportFolderServerLayout(t *testing.T) {
	m, _ := newTestManager(t)
	src := seedServerLayout(t, m)
	before := tree(t, src)

	id, err := m.ImportFolder(context.Background(), "server", "Server game", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	if after := tree(t, src); !slices.Equal(before, after) {
		t.Errorf("source changed:\nbefore %v\nafter  %v", before, after)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	want := map[string]string{
		"saves/a.zip":        "save-a",
		"saves/b.zip":        "save-b",
		"mods/mod-list.json": "{}",
	}
	for _, f := range ConfigFiles {
		want["config/"+f] = "body of " + f
	}
	for p, body := range want {
		got, err := os.ReadFile(filepath.Join(w, p)) //nolint:gosec // a test temp file
		if err != nil || string(got) != body {
			t.Errorf("%s: %q, %v", p, got, err)
		}
	}
	for _, p := range []string{"config/rconpw", "config/config.ini", "config/mapexchangestring.txt", "saves/notes.txt", "saves/deep", "saves/c.zip"} {
		if _, err := os.Lstat(filepath.Join(w, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s should not be copied: %v", p, err)
		}
	}
	assertNoStaging(t, m)
}

func TestImportFolderCopiesInvalidJSONConfigAsIs(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "f", "a.zip"), "s", t0)
	write(t, filepath.Join(m.dirs.Imports, "f", "config", "server-settings.json"), "{not json", t0)
	id, err := m.ImportFolder(context.Background(), "f", "W", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(m.dirs.Worlds, id, "config", "server-settings.json")) //nolint:gosec // a test temp file
	if err != nil || string(got) != "{not json" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestImportFolderSaveClashRefusesAndNamesTheFile(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "clash", "same.zip"), "top", t0)
	write(t, filepath.Join(m.dirs.Imports, "clash", "saves", "same.zip"), "inner", t0)
	write(t, filepath.Join(m.dirs.Imports, "clash", "saves", "other.zip"), "x", t0)
	_, err := m.ImportFolder(context.Background(), "clash", "W", "2.0.72", false)
	if !errors.Is(err, ErrSaveClash) {
		t.Fatalf("got %v, want ErrSaveClash", err)
	}
	if !strings.Contains(err.Error(), "same.zip") {
		t.Errorf("error does not name the file: %v", err)
	}
	if list, _ := m.List(context.Background()); len(list) != 0 {
		t.Errorf("a world was made: %+v", list)
	}
	assertNoStaging(t, m)
	// The listing still shows the folder, so the page can show the error.
	if _, err := m.InboxEntry("clash"); err != nil {
		t.Errorf("InboxEntry: %v", err)
	}
}

func TestImportFolderTopLevelOnlyStillWorks(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "flat", "one.zip"), "1", t0)
	id, err := m.ImportFolder(context.Background(), "flat", "Flat", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.dirs.Worlds, id, "saves", "one.zip")); err != nil {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(m.dirs.Worlds, id, "config")); len(entries) != 1 || entries[0].Name() != ServerSettingsFile {
		t.Errorf("config holds %v, want only the server-settings.json Foreman creates", entries)
	}
}

func TestImportFolderSkipsSymlinksInSavesAndConfig(t *testing.T) {
	m, _ := newTestManager(t)
	outside := filepath.Join(t.TempDir(), "secret")
	write(t, outside, "secret", t0)
	src := filepath.Join(m.dirs.Imports, "links")
	write(t, filepath.Join(src, "saves", "real.zip"), "r", t0)
	write(t, filepath.Join(src, "config", "map-settings.json"), "{}", t0)
	for _, l := range []string{"saves/link.zip", "config/server-settings.json"} {
		if err := os.Symlink(outside, filepath.Join(src, l)); err != nil {
			t.Fatal(err)
		}
	}
	id, err := m.ImportFolder(context.Background(), "links", "L", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	if _, err := os.Lstat(filepath.Join(w, "saves/link.zip")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("saves/link.zip should not be copied: %v", err)
	}
	// The linked settings file is skipped; the file there is the one Foreman made.
	if b, err := os.ReadFile(filepath.Join(w, "config/server-settings.json")); err != nil || strings.Contains(string(b), "secret") { //nolint:gosec // a test temp folder
		t.Errorf("config/server-settings.json followed the link: %q, %v", b, err)
	}
	for _, p := range []string{"saves/real.zip", "config/map-settings.json"} {
		if _, err := os.Lstat(filepath.Join(w, p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestImportFolderIgnoresSymlinkedSavesAndConfigFolders(t *testing.T) {
	m, _ := newTestManager(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "x.zip"), "x", t0)
	write(t, filepath.Join(outside, "server-settings.json"), "{}", t0)
	src := filepath.Join(m.dirs.Imports, "dirs")
	write(t, filepath.Join(src, "top.zip"), "t", t0)
	for _, l := range []string{"saves", "config"} {
		if err := os.Symlink(outside, filepath.Join(src, l)); err != nil {
			t.Fatal(err)
		}
	}
	id, err := m.ImportFolder(context.Background(), "dirs", "D", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	if _, err := os.Lstat(filepath.Join(w, "saves/x.zip")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("saves/x.zip should not be copied: %v", err)
	}
	// The linked config folder is skipped; the file there is the one Foreman made.
	if b, err := os.ReadFile(filepath.Join(w, "config/server-settings.json")); err != nil || string(b) == "{}" { //nolint:gosec // a test temp folder
		t.Errorf("config/server-settings.json came from the link: %q, %v", b, err)
	}
}

func TestInboxCountsSavesFolder(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "both", "top.zip"), "t", t0)
	write(t, filepath.Join(m.dirs.Imports, "both", "saves", "a.zip"), "a", t0)
	write(t, filepath.Join(m.dirs.Imports, "both", "saves", "b.zip"), "bb", t0)
	f, err := m.InboxEntry("both")
	if err != nil {
		t.Fatal(err)
	}
	if f.Saves != 3 || f.Bytes != 4 {
		t.Errorf("got %d saves, %d bytes", f.Saves, f.Bytes)
	}
}

// SPEC 14.8: server-settings.json holds the game password, so an imported
// config file is readable by the game's group only. Saves and mods keep
// FileMode.
func TestImportFolderCopiesConfigFilesAt0640(t *testing.T) {
	m, _ := newTestManager(t)
	seedServerLayout(t, m)
	id, err := m.ImportFolder(context.Background(), "server", "Server game", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	w := filepath.Join(m.dirs.Worlds, id)
	for _, f := range ConfigFiles {
		if got := mode(t, filepath.Join(w, ConfigDir, f)); got != 0o640 {
			t.Errorf("%s has mode %v, want 0640", f, got)
		}
	}
	for _, p := range []string{"saves/a.zip", "mods/mod-list.json"} {
		if got := mode(t, filepath.Join(w, p)); got != FileMode {
			t.Errorf("%s has mode %v, want %v", p, got, FileMode)
		}
	}
}

// SPEC 5.5: a folder whose save name clashes is listed as not importable,
// so the admin sees why before submitting.
func TestInboxMarksASaveClash(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "clash", "same.zip"), "top", t0)
	write(t, filepath.Join(m.dirs.Imports, "clash", "saves", "same.zip"), "inner", t0)
	write(t, filepath.Join(m.dirs.Imports, "fine", "a.zip"), "x", t0)
	list, err := m.Inbox(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]InboxFolder{}
	for _, f := range list {
		got[f.Name] = f
	}
	if c := got["clash"]; c.Importable() || !errors.Is(c.Clash, ErrSaveClash) || !strings.Contains(c.Clash.Error(), "same.zip") {
		t.Errorf("clash folder: %+v", c)
	}
	if f := got["fine"]; !f.Importable() || f.Clash != nil {
		t.Errorf("fine folder: %+v", f)
	}
}
