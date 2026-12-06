package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

func fileThere(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func saveDeleteSnapshots(t *testing.T, worlds *world.Manager, id string) []world.Snapshot {
	t.Helper()
	snaps, err := worlds.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(snaps, func(s world.Snapshot) bool { return s.Reason != world.ReasonSaveDelete })
}

// SPEC 5.11, 6.2, 12.9: each save has a Delete that opens a confirmation
// naming the save; confirming takes the snapshot, records the delete and
// removes only that file, and the saves page then says so with a link to
// the snapshot that holds it.
func TestSaveDelete(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, dir := savesWorld(t, hn)

	list := hn.get(savesPath(id), withCookie(c)).Body.String()
	for _, name := range []string{"old.zip", "new.zip"} {
		if !strings.Contains(list, `href="`+saveDeletePath(id, name)+`"`) || !strings.Contains(list, "Delete "+name) {
			t.Errorf("the saves page has no Delete for %s", name)
		}
	}

	rec := hn.get(saveDeletePath(id, "old.zip"), withCookie(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm page: %d", rec.Code)
	}
	confirm := rec.Body.String()
	for _, want := range []string{"Delete the save <code>old.zip</code> of Family base?", "Take a snapshot of Family base first",
		`action="` + saveDeletePath(id, "old.zip") + `"`, `href="` + savesPath(id) + `"`, "Delete save", `id="act-save-delete"`} {
		if !strings.Contains(confirm, want) {
			t.Errorf("confirm page lacks %q", want)
		}
	}
	if !fileThere(t, filepath.Join(dir, "saves", "old.zip")) {
		t.Fatal("opening the confirmation deleted the save")
	}

	rec = hn.post(saveDeletePath(id, "old.zip"), url.Values{}, withCookie(c))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d\n%s", rec.Code, rec.Body.String())
	}
	if fileThere(t, filepath.Join(dir, "saves", "old.zip")) || !fileThere(t, filepath.Join(dir, "saves", "new.zip")) {
		t.Error("the delete did not remove exactly old.zip")
	}
	snaps := saveDeleteSnapshots(t, hn.worlds, id)
	if len(snaps) != 1 || snaps[0].TakenBy != "alice" {
		t.Fatalf("save-delete snapshots %+v", snaps)
	}
	if !fileThere(t, filepath.Join(hn.worlds.Dirs().Snapshots, id, snaps[0].Name, "saves", "old.zip")) {
		t.Error("the snapshot does not hold the deleted save")
	}
	if got := hn.audits(AuditSaveDelete); len(got) != 1 || got[0] != "alice "+id+" old.zip" {
		t.Errorf("audit %v", got)
	}

	after := hn.get(rec.Header().Get("Location"), withCookie(c)).Body.String()
	if !strings.Contains(after, "Deleted <code>old.zip</code>.") || !strings.Contains(after, snapshotsPath(id)+"?undo="+snaps[0].Name) {
		t.Errorf("the saves page does not say the save was deleted:\n%.3000s", after)
	}
}

// SPEC 5.11: no link can claim a delete that did not happen.
func TestSaveDeletedToastNeedsTheDelete(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, _ := savesWorld(t, hn)
	snap, err := hn.worlds.Snapshot(id, mustManualSnapshot(t, hn.worlds, id))
	if err != nil {
		t.Fatal(err)
	}
	for what, q := range map[string]url.Values{
		"a save still there":       {"deleted": {"new.zip"}, "snapshot": {snap.Name}},
		"a manual snapshot":        {"deleted": {"gone.zip"}, "snapshot": {snap.Name}},
		"no such snapshot":         {"deleted": {"gone.zip"}, "snapshot": {"20260101T000000Z"}},
		"a path for the snapshot":  {"deleted": {"gone.zip"}, "snapshot": {"../x"}},
		"a path for the save name": {"deleted": {"../world.json"}, "snapshot": {snap.Name}},
	} {
		body := hn.get(savesPath(id)+"?"+q.Encode(), withCookie(c)).Body.String()
		if strings.Contains(body, "Deleted ") {
			t.Errorf("%s: the page claims a delete", what)
		}
	}
}

func mustManualSnapshot(t *testing.T, worlds *world.Manager, id string) string {
	t.Helper()
	s, err := worlds.TakeSnapshot(id, "mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	return s.Name
}

// SPEC 5.11: only a listed save can be deleted. A partial save the game is
// still writing, a missing file, a path out of the folder and a newer
// Foreman's world are refused, and nothing changes.
func TestSaveDeleteRefusals(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, dir := savesWorld(t, hn)
	if err := os.WriteFile(filepath.Join(dir, "saves", "_autosave1.tmp.zip"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hn.get(savesPath(id), withCookie(c)).Body.String(), "_autosave1.tmp.zip") {
		t.Error("the page lists a partial save")
	}
	for _, name := range []string{"_autosave1.tmp.zip", "gone.zip", "..%2Fworld.json", "..%2F..%2Fx.zip", "%2E%2E"} {
		path := "/worlds/" + id + "/saves/" + name + "/delete"
		if rec := hn.get(path, withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", name, rec.Code)
		}
		if rec := hn.post(path, url.Values{}, withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s: %d, want 404", name, rec.Code)
		}
	}
	if !fileThere(t, filepath.Join(dir, "saves", "_autosave1.tmp.zip")) || !fileThere(t, filepath.Join(dir, "world.json")) {
		t.Error("a refused delete removed a file")
	}

	if err := os.WriteFile(filepath.Join(dir, world.MetaFile), []byte(`{"format_version":9,"name":"Future"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if body := hn.get(savesPath(id), withCookie(c)).Body.String(); strings.Contains(body, "/delete") {
		t.Error("a newer Foreman's world offers Delete")
	}
	if rec := hn.post(saveDeletePath(id, "old.zip"), url.Values{}, withCookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("newer world: %d, want 404", rec.Code)
	}
	if len(saveDeleteSnapshots(t, hn.worlds, id)) != 0 || len(hn.audits(AuditSaveDelete)) != 0 {
		t.Error("a refused delete took a snapshot or was audited")
	}
	for _, rec := range []*httptest.ResponseRecorder{hn.get(saveDeletePath(id, "old.zip")), hn.post(saveDeletePath(id, "old.zip"), url.Values{})} {
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, PathSignIn) {
			t.Errorf("signed out: %d to %q", rec.Code, loc)
		}
	}
}

// SPEC 5.11: the save the running game loaded has no Delete, and a delete
// of it is refused in words, with nothing changed. Another save of the
// running world can go.
func TestSaveDeleteRefusesTheRunningSave(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	dir := filepath.Join(g.worlds.Dirs().Worlds, id)
	if err := g.ctrl.Start(context.Background(), id, game.Actor{UserID: 1, Username: "alice"}, game.StartOptions{}); err != nil {
		t.Fatal(err)
	}
	st := g.ctrl.Status(id)
	if st.State != game.StateRunning || st.Save == "" {
		t.Fatalf("status %s, save %q", st.State, st.Save)
	}
	// The fake game names its own save in its log; make sure that file is
	// in the folder, older than base.zip, beside base.zip.
	loaded := filepath.Join(dir, world.SavesDir, st.Save)
	if !fileThere(t, loaded) {
		b, err := os.ReadFile(filepath.Join(dir, world.SavesDir, "base.zip")) //nolint:gosec // a test temp folder
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(loaded, b, 0o600); err != nil { //nolint:gosec // the name the fake game logged, in a test temp folder
			t.Fatal(err)
		}
		at := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(loaded, at, at); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(dir, world.SavesDir, "base.zip")
	if st.Save == "base.zip" {
		t.Fatal("the test needs a loaded save other than base.zip")
	}
	page := g.get(savesPath(id))
	if strings.Contains(page, saveDeletePath(id, st.Save)) || !strings.Contains(page, saveDeletePath(id, "base.zip")) {
		t.Errorf("Delete links on a running world are wrong:\n%.3000s", page)
	}
	rep := g.post(saveDeletePath(id, st.Save), url.Values{})
	if rep.StatusCode != http.StatusConflict || !strings.Contains(rep.body, "The running game loaded this save") {
		t.Errorf("delete of the running save: %d\n%.2000s", rep.StatusCode, rep.body)
	}
	if !fileThere(t, loaded) || len(saveDeleteSnapshots(t, g.worlds, id)) != 0 || len(g.audits(AuditSaveDelete)) != 0 {
		t.Error("a refused delete changed something")
	}
	if rep := g.post(saveDeletePath(id, "base.zip"), url.Values{}); rep.StatusCode != http.StatusSeeOther || fileThere(t, other) {
		t.Errorf("delete of another save: %d", rep.StatusCode)
	}
}

// SPEC 5.11: while Docker cannot say which save a game loaded, every delete
// would be refused, so no row offers one and the page says why once; a
// hand-made post is refused all the same.
func TestSaveDeleteHiddenWhileTheLoadedSaveIsUnknown(t *testing.T) {
	hn := newHarnessWith(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		c, _ := startController(t, "unix://"+filepath.Join(t.TempDir(), "no-docker.sock"), worlds, st, io.Discard)
		return c
	})
	c := hn.signIn()
	id, dir := savesWorld(t, hn)
	body := hn.get(savesPath(id), withCookie(c)).Body.String()
	if strings.Contains(body, "/delete") || !strings.Contains(body, "Saves cannot be deleted while the game runs") {
		t.Errorf("the page offers Delete or does not say why not:\n%.3000s", body)
	}
	rec := hn.post(saveDeletePath(id, "old.zip"), url.Values{}, withCookie(c))
	if rec.Code != http.StatusConflict || !fileThere(t, filepath.Join(dir, "saves", "old.zip")) {
		t.Errorf("a hand-made delete: %d", rec.Code)
	}
}

// SPEC 6.2: a save the game wrote again after the snapshot is kept, and
// the page says so in words.
func TestSaveDeleteChangedWords(t *testing.T) {
	_, msg, _ := (&server{}).saveDeleteRefusal(nil, nil, store.User{}, world.ErrSaveChanged)
	if msg.Key != "worlds.saves.delete.changed" {
		t.Errorf("message %q", msg.Key)
	}
}

// SPEC 5.8: every form that names a new world takes its length limit from
// world.MaxWorldName, the limit the server holds it to, not a copy of it.
func TestWorldNameFieldsUseTheServerLimit(t *testing.T) {
	for _, f := range []string{"clone", "generate", "import", "worldfile"} {
		b, err := templateFS.ReadFile("templates/" + f + ".html")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `required maxlength="{{.MaxName}}"`) || strings.Contains(string(b), `required maxlength="100"`) {
			t.Errorf("%s.html: the name field's maxlength is not MaxName", f)
		}
	}
	for what, got := range map[string]int{"clone": ClonePage{}.MaxName(), "generate": GenerateForm{}.MaxName(),
		"import": ImportForm{}.MaxName(), "world file": WorldFilePage{}.MaxName()} {
		if got != world.MaxWorldName {
			t.Errorf("%s: MaxName %d, want %d", what, got, world.MaxWorldName)
		}
	}
}
