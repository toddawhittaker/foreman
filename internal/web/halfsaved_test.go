package web

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// blockFile puts a directory with a file in it where a world's config file
// goes, so writing the file over it fails.
func blockFile(t *testing.T, worldDir, file string) {
	t.Helper()
	p := filepath.Join(worldDir, world.ConfigDir, file)
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// SPEC 5.6, 11.3: when step 4's save writes the first of its two files and
// the second fails, the page says which file was saved and which was not.
func TestNewMapSaveSaysWhichFileWasSaved(t *testing.T) {
	hn := newGenerateHarness(t, nil)
	c := hn.signIn()
	id := newMapWorld(t, hn, c)
	page := getLong(hn, newMapPath(id)+"?wait=1", c).Body.String()
	m := regexp.MustCompile(`(?s)<form method="post" action="` + newMapPath(id) + `"[^>]*>(.*?)</form>`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no step 3 form:\n%s", page)
	}
	form := fieldValues(m[1])
	form.Set("mg.width", "100")
	blockFile(t, filepath.Join(hn.worlds.Dirs().Worlds, id), world.MapSettingsFile)
	rec := hn.postLong(newMapPath(id), form, c)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d:\n%s", rec.Code, rec.Body.String())
	}
	if !hn.config(id, world.MapGenSettingsFile).Found {
		t.Fatal("the first file was not written, so this test fails nothing")
	}
	body := html.UnescapeString(rec.Body.String())
	if !strings.Contains(body, "Foreman saved map-gen-settings.json, but could not save map-settings.json") {
		t.Errorf("the page does not say which file was saved:\n%s", body)
	}
}

// SPEC 11.3: when a settings confirmation on a stopped world has written
// its first file and the second write fails, the page says which file was
// saved rather than that nothing was, taking the writer's word for it. A
// failure the writer does not call partial names no file, even when a
// file already holds what the confirmation meant to write. The snapshot
// was taken before either write, and nothing here removes it.
func TestSettingsConfirmSaysWhichFileWasSaved(t *testing.T) {
	r := newSettingsRig(t)
	next := strings.Replace(settingsFile, `"name": "Family base"`, `"name": "Renamed"`, 1)
	if next == settingsFile {
		t.Fatal("the test's settings file has no name to change")
	}
	seen, err := r.worlds.ReadConfig(r.id, world.ServerSettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	c := &pendingChange{WorldID: r.id, Files: []pendingFile{
		{File: world.ServerSettingsFile, Hash: seen.Hash, New: []byte(next)},
		{File: world.ServerAdminListFile, New: []byte(`["alice"]`)},
	}}
	// The first file holds what the confirmation writes.
	r.write(world.ServerSettingsFile, next)
	u, _, err := r.store.UserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	failed := func(err error) (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, r.path("/confirm"), nil)
		req.SetPathValue("id", r.id)
		r.srv().settings.saveFailed(rec, req, u, r.id, c, err)
		return rec.Code, html.UnescapeString(rec.Body.String())
	}
	const said = "Foreman saved server-settings.json, but could not save server-adminlist.json"
	code, body := failed(&world.PartialWriteError{Written: []string{world.ServerSettingsFile}, Err: errors.New("disk full")})
	if code != http.StatusInternalServerError {
		t.Fatalf("status %d:\n%s", code, body)
	}
	if !strings.Contains(body, said) {
		t.Errorf("the page does not say which file was saved:\n%s", body)
	}
	if strings.Contains(body, "Nothing was written") {
		t.Errorf("the page says nothing was written:\n%s", body)
	}
	if _, body := failed(errors.New("disk full")); strings.Contains(body, "Foreman saved") {
		t.Errorf("a failure that wrote nothing names a saved file:\n%s", body)
	}
}

// SPEC 5.6, 11.3: the map files named as saved are the ones the writer
// says it wrote, never a file that merely already held the same bytes.
func TestNewMapPartialTakesTheWritersWord(t *testing.T) {
	files := world.NewMapFiles{MapGenSettings: []byte(`{"width":1}`), MapSettings: []byte(`{"pollution":{}}`)}
	if saved, failed := newMapPartial(errors.New("docker down"), files); saved != nil || failed != nil {
		t.Errorf("a failure that wrote nothing: saved %q, failed %q", saved, failed)
	}
	saved, failed := newMapPartial(&world.PartialWriteError{Written: []string{world.MapGenSettingsFile}, Err: errors.New("disk full")}, files)
	if strings.Join(saved, ",") != world.MapGenSettingsFile || strings.Join(failed, ",") != world.MapSettingsFile {
		t.Errorf("saved %q, failed %q", saved, failed)
	}
}
