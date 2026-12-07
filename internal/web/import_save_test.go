package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

func fixtureBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "savefile", "testdata", name)) //nolint:gosec // a fixed test fixture
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func putInboxSave(t *testing.T, hn *harness, folder string, content []byte) {
	t.Helper()
	dir := filepath.Join(hn.worlds.Dirs().Imports, folder)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.zip"), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImportFolderTakesTheVersionFromTheSave(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	putInboxSave(t, hn, "real", fixtureBytes(t, "2.1.24-space-age.zip"))
	putInboxSave(t, hn, "broken", saveZip(t))

	body := hn.get(PathImport, withCookie(c)).Body.String()
	if !strings.Contains(body, "made with Factorio 2.1.24, Space Age") || !strings.Contains(body, `data-game-version="2.1.24" data-space-age`) {
		t.Errorf("radio label or data attributes missing:\n%s", body)
	}
	rec := hn.postLive(PathImportFolder, url.Values{"folder": {"broken"}, "name": {"B"}}, c)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "three numbers") {
		t.Errorf("unreadable save, empty version: %d", rec.Code)
	}
	hn.wantRedirect(hn.postLive(PathImportFolder, url.Values{"folder": {"real"}, "name": {"R"}}, c), "/worlds/r?imported=1")
	list, _ := hn.worlds.List(context.Background())
	if len(list) != 1 || list[0].GameVersion != "2.1.24" || !list[0].SpaceAge {
		t.Errorf("list %+v", list)
	}
}

func TestImportFolderPrefillsWhenThereIsOneFolder(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	putInboxSave(t, hn, "only", fixtureBytes(t, "2.1.24-space-age.zip"))
	body := hn.get(PathImport, withCookie(c)).Body.String()
	for _, want := range []string{`value="only" data-name="only" data-game-version="2.1.24" data-space-age checked`,
		`name="game_version_typed" type="text" value=""`, "Same as the save (2.1.24)",
		`aria-describedby="folder-space-age-hint folder-space-age-warning" checked`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestImportUploadTakesTheVersionFromTheSave(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	rec := hn.postImportUpload(c, map[string]string{"name": "Plain"}, "a.zip", saveZip(t))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "could not read the game version or Space Age") {
		t.Errorf("unreadable save, empty version: %d", rec.Code)
	}
	hn.noStaging()
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Real"}, "a.zip", fixtureBytes(t, "2.0.77-space-age.zip")), "/worlds/real?imported=1")
	list, _ := hn.worlds.List(context.Background())
	if len(list) != 1 || list[0].GameVersion != "2.0.77" || !list[0].SpaceAge {
		t.Errorf("list %+v", list)
	}
}

// A bulk import whose request the browser abandoned is not a server fault:
// the folders are skipped and nothing is logged at ERROR. A real failure
// still is.
func TestBulkImportLogsOnlyRealFailures(t *testing.T) {
	hn := newHarness(t, nil)
	s := &server{cfg: hn.cfg, log: hn.slog, worlds: hn.worlds, render: mustRenderer(t)}
	putInboxSave(t, hn, "real", fixtureBytes(t, "2.1.24-space-age.zip"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := s.importMany(ctx, []string{"real", "other"}, false, game.Actor{})
	if len(res.Imported) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("result = %+v, want both skipped", res)
	}
	if hn.logs.String() != "" {
		t.Errorf("a cancelled import was logged:\n%s", hn.logs.String())
	}

	s.logUnlessCancelled("import folder", "real", errors.New("disk gone"))
	lines := logLines(t, hn)
	if len(lines) != 1 || lines[0]["level"] != "ERROR" {
		t.Errorf("a real failure was not logged as an error: %v", lines)
	}
}

// SPEC 17.9: a skipped folder links to the Import page with only that folder
// ticked. A name that is not an inbox folder ticks nothing.
func TestSkippedFolderLinksToImportingItAlone(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	putInboxSave(t, hn, "real", fixtureBytes(t, "2.1.24-space-age.zip"))
	putInboxSave(t, hn, "plain", fixtureBytes(t, "2.0.77-no-space-age.zip"))
	putInboxSave(t, hn, "broken", saveZip(t))

	rec := hn.postLive(PathImportFolder, url.Values{"folder": {"real", "broken"}}, c)
	if want := `<a href="/import?folder=broken">Import <code>broken</code> on its own</a>`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("no link to import the skipped folder alone:\n%s", rec.Body.String())
	}

	body := hn.get(PathImport+"?folder=broken", withCookie(c)).Body.String()
	if !strings.Contains(body, `value="broken" data-name="broken" checked`) {
		t.Errorf("broken is not ticked:\n%s", body)
	}
	if strings.Contains(body, `value="plain" data-name="plain" data-game-version="2.0.77" checked`) {
		t.Error("another folder is ticked")
	}

	// The page's way-in choice is a checked radio too, so only the folder boxes count.
	folderTicked := regexp.MustCompile(`name="folder"[^>]* checked`)
	for _, bad := range []string{"../x", ".hidden", "missing"} {
		rec := hn.get(PathImport+"?folder="+url.QueryEscape(bad), withCookie(c))
		if rec.Code != http.StatusOK || folderTicked.MatchString(rec.Body.String()) {
			t.Errorf("folder=%q: status %d, or a folder is ticked", bad, rec.Code)
		}
	}
}

// SPEC 5.5, 9.8: an uploaded save that used mods lands on the plan that
// matches the world's mods to it, with the import's Done toast, so one click
// installs them. A save with only built-in mods, or whose mods cannot be
// read, lands on the world's page as before.
func TestImportUploadOpensTheMatchForAModdedSave(t *testing.T) {
	g := newModsRig(t, true)
	rec := g.postImportUpload(g.cookie, map[string]string{"name": "Modded"}, "a.zip", fixtureBytes(t, "2.1.24-space-age-testmod.zip"))
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !regexp.MustCompile(`^/worlds/modded/mods/plan\?draft=[A-Za-z0-9_-]+&imported=1$`).MatchString(loc) {
		t.Fatalf("got %d to %q, want 303 to the match's draft", rec.Code, loc)
	}
	body := g.harness.get(rec.Header().Get("Location"), withCookie(g.cookie), withHeader("Sec-Fetch-Site", "same-origin")).Body.String()
	wantIn(t, "match after upload", body, `data-drop="`+importedQuery+`"`, "Imported Modded.", "foreman-test")

	g.wantRedirect(g.postImportUpload(g.cookie, map[string]string{"name": "Plain"}, "a.zip", fixtureBytes(t, "2.1.24-space-age.zip")), "/worlds/plain?imported=1")
	g.wantRedirect(g.postImportUpload(g.cookie, map[string]string{"name": "Broken", "game_version": "2.1.24", "space_age": "on"}, "a.zip", saveZip(t)), "/worlds/broken?imported=1")
	if body := g.get("/worlds/broken?imported=1"); !strings.Contains(body, "Imported Broken.") {
		t.Error("the world page after an unreadable save has no Done message")
	}
}

// SPEC 5.5: the upload form leaves the version and Space Age as the save
// was made, since it is read only on upload.
func TestImportUploadFormDefaultsToTheSave(t *testing.T) {
	hn := newHarness(t, nil)
	body := hn.get(PathImport, withCookie(hn.signIn())).Body.String()
	wantIn(t, "upload form", body, `id="upload-version-same">As the save was made (read on upload)</option>`,
		`id="upload-space-age" name="space_age" value="save" checked>`, `name="space_age" value="on" aria-describedby="upload-space-age-on-hint">`,
		`name="space_age" value="off" aria-describedby="upload-space-age-off-hint">`)
}

// SPEC 5.5: left as the save was made, an upload takes Space Age from the
// save, with or without a version chosen.
func TestImportUploadTakesSpaceAgeFromTheSave(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Plain", "space_age": "save"}, "a.zip", fixtureBytes(t, "2.1.24-no-space-age.zip")), "/worlds/plain?imported=1")
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Space"}, "a.zip", fixtureBytes(t, "2.1.24-space-age.zip")), "/worlds/space?imported=1")
	// No Docker Hub here, so the chosen version is unchecked.
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Typed", "game_version": "2.1.24"}, "a.zip", fixtureBytes(t, "2.1.24-space-age.zip")), "/worlds/typed?imported=1&unchecked=1")
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Old"}, "a.zip", fixtureBytes(t, "1.1.110-vanilla.zip")), "/worlds/old?imported=1")
	want := map[string]bool{"Plain": false, "Space": true, "Typed": true, "Old": false}
	list, _ := hn.worlds.List(context.Background())
	for _, w := range list {
		if sa, ok := want[w.Name]; !ok || w.SpaceAge != sa {
			t.Errorf("%s: Space Age %v", w.Name, w.SpaceAge)
		}
	}
	if len(list) != len(want) {
		t.Errorf("list %+v", list)
	}
}

// SPEC 5.5: a Space Age choice that differs from the save is kept, and the
// new world's page warns what the first start does to the save before it
// can be started. A choice that matches the save warns of nothing.
func TestImportUploadWarnsWhenSpaceAgeDiffersFromTheSave(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "On", "space_age": "on"}, "a.zip", fixtureBytes(t, "2.1.24-no-space-age.zip")), "/worlds/on?imported=1&spaceage=on")
	wantIn(t, "world page", hn.get("/worlds/on?imported=1&spaceage=on", withCookie(c)).Body.String(),
		`id="import-space-age-warning"`, i18n.English.T("worlds.import.space_age_on_warning"))
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Off", "space_age": "off"}, "a.zip", fixtureBytes(t, "2.1.24-space-age.zip")), "/worlds/off?imported=1&spaceage=off")
	wantIn(t, "world page", hn.get("/worlds/off?imported=1&spaceage=off", withCookie(c)).Body.String(), i18n.English.T("worlds.import.space_age_off_warning"))
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "Same", "space_age": "on"}, "a.zip", fixtureBytes(t, "2.1.24-space-age.zip")), "/worlds/same?imported=1")
	for name, sa := range map[string]bool{"On": true, "Off": false, "Same": true} {
		list, _ := hn.worlds.List(context.Background())
		for _, w := range list {
			if w.Name == name && w.SpaceAge != sa {
				t.Errorf("%s: Space Age %v", name, w.SpaceAge)
			}
		}
	}
}

// SPEC 5.5: a save that cannot be read is refused unless both the version
// and Space Age were chosen, and the form says to upload it again.
func TestImportUploadRefusesAnUnreadableSaveLeftAsMade(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	for _, fields := range []map[string]string{{"name": "A"}, {"name": "B", "game_version": "2.1.24"}, {"name": "C", "space_age": "off"}} {
		rec := hn.postImportUpload(c, fields, "a.zip", saveZip(t))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%v: status %d", fields, rec.Code)
		}
		wantIn(t, "refusal", rec.Body.String(), `href="#upload-source"`, "then upload the save again")
	}
	hn.noStaging()
	hn.wantRedirect(hn.postImportUpload(c, map[string]string{"name": "D", "game_version": "2.1.24", "space_age": "off"}, "a.zip", saveZip(t)), "/worlds/d?imported=1&unchecked=1")
}

// SPEC 5.5: Space Age still cannot be turned on for a 1.1 save.
func TestImportUploadRefusesSpaceAgeFor1_1(t *testing.T) {
	hn := newHarness(t, nil)
	rec := hn.postImportUpload(hn.signIn(), map[string]string{"name": "Old", "space_age": "on"}, "a.zip", fixtureBytes(t, "1.1.110-vanilla.zip"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d", rec.Code)
	}
	wantIn(t, "refusal", rec.Body.String(), `href="#upload-space-age"`, "For a Factorio 1.1 world, choose", `value="on" aria-describedby="upload-space-age-on-hint" checked>`)
}

// SPEC 10.7, 5.5: a version chosen over the save's is still checked.
func TestImportUploadChecksAChosenVersion(t *testing.T) {
	g := newImportRig(t, &fakeReleases{versions: []string{"2.1.25"}})
	rec := g.postImportUpload(g.cookie, map[string]string{"name": "A", "game_version": "2.0.99"}, "a.zip", fixtureBytes(t, "2.0.77-no-space-age.zip"))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Factorio 2.0.99 is not a downloaded game image") {
		t.Errorf("status %d", rec.Code)
	}
	g.wantRedirect(g.postImportUpload(g.cookie, map[string]string{"name": "B", "game_version": "2.1.25"}, "a.zip", fixtureBytes(t, "2.0.77-no-space-age.zip")), "/worlds/b?imported=1")
	if w := g.worldByName("B"); w.GameVersion != "2.1.25" || w.SpaceAge {
		t.Errorf("world %+v", w)
	}
}
