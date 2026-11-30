package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 6.5, 17.9: Undo of a mod change on the Mods tab of a world that is
// not active restores at once and comes back to the Mods tab, whose toast
// says so and links to the world's snapshots, where the undo is named.
func TestModsUndoReturnsToTheModsTab(t *testing.T) {
	g := newModsRig(t, false)
	g.world20("Alpha")
	b := g.world20("Second")
	snap, err := g.worlds.AutoSnapshot(b, world.ReasonMods, world.LabelBeforeMods, "alice")
	if err != nil {
		t.Fatal(err)
	}
	offer := modsUndo(b, actionResult{Action: game.AuditMods, Undo: snap.Name}, modsPath(b))
	if want := restorePath(b, snap.Name) + "?return=" + url.QueryEscape(modsPath(b)); offer.Path != want {
		t.Fatalf("undo offer %q, want %q", offer.Path, want)
	}
	form := g.get(offer.Path)
	wantIn(t, "confirmation", form, `action="`+restorePath(b, snap.Name)+`?return=%2Fworlds%2F`+b+`%2Fmods"`, `<a href="`+modsPath(b)+`">`)

	rep := g.post(offer.Path, url.Values{})
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, modsPath(b)+"?") {
		t.Fatalf("undo: %d to %q\n%s", rep.StatusCode, loc, rep.body)
	}
	list, _ := g.worlds.Snapshots(b)
	if len(list) != 2 || list[0].Reason != world.ReasonBeforeRestore {
		t.Fatalf("snapshots after the undo: %+v", list)
	}
	body := g.get(loc)
	wantIn(t, "mods tab", toastRegion(body), "Second is restored from the snapshot &#34;Before mod change&#34;. ",
		`<a href="`+snapshotsPath(b)+`?undo=`+list[0].Name+`">Open its snapshots</a>`,
		`data-drop="restored-world restored-snap restored-undo"`)
}

// SPEC 14.17: a return to anything but one of Foreman's own paths is
// refused, and the restore lands where it always did, the world's
// Snapshots page.
func TestRestoreRefusesAForgedReturn(t *testing.T) {
	ls := newLiveServer(t, nil)
	hn := ls.harness
	c := hn.signIn()
	hn.seedActiveElsewhere()
	id, first, _ := hn.seedTwoSnapshots()
	for _, ret := range []string{"//evil.example/x", "https://evil.example/", "javascript:alert(1)", `/\evil.example`, "/\t/evil.example", "worlds", PathSignOut, "/" + strings.Repeat("a", 2100)} {
		path := withReturn(restorePath(id, first.Name), ret)
		if form := hn.get(path, withCookie(c)).Body.String(); !strings.Contains(form, `action="`+restorePath(id, first.Name)+`"`) {
			t.Errorf("%q: the confirmation carries it on:\n%s", ret, between(form, "<form", ">"))
		}
		rep := ls.do(http.MethodPost, path, url.Values{}, http.Header{"Cookie": {c.String()}})
		if loc := rep.Header.Get("Location"); rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, snapshotsPath(id)+"?undo=") {
			t.Errorf("%q: %d to %q", ret, rep.StatusCode, loc)
		}
	}
}

// SPEC 14.17: an encoded slash is a local path, and stays one: the redirect
// keeps it encoded, so a browser never reads it as another host.
func TestRestoreReturnKeepsAnEncodedSlashLocal(t *testing.T) {
	ls := newLiveServer(t, nil)
	hn := ls.harness
	c := hn.signIn()
	id, first, _ := hn.seedTwoSnapshots()
	rep := ls.do(http.MethodPost, withReturn(restorePath(id, first.Name), "/%2F%2Fevil.example"), url.Values{}, http.Header{"Cookie": {c.String()}})
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || strings.HasPrefix(loc, "//") || strings.Contains(loc, "://") || !strings.HasPrefix(loc, "/") {
		t.Errorf("encoded slash: %d to %q", rep.StatusCode, loc)
	}
}

// A restore begun on the Snapshots tab comes back to it, with the toast.
func TestRestoreFromTheSnapshotsTabReturnsThere(t *testing.T) {
	ls := newLiveServer(t, nil)
	hn := ls.harness
	c := hn.signIn()
	hn.seedActiveElsewhere()
	id, first, _ := hn.seedTwoSnapshots()
	rep := ls.do(http.MethodPost, restorePath(id, first.Name)+"?from="+fromAll, url.Values{}, http.Header{"Cookie": {c.String()}})
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, PathSnapshots+"?") {
		t.Fatalf("restore: %d to %q", rep.StatusCode, loc)
	}
	wantIn(t, "snapshots tab", toastRegion(hn.get(loc, withCookie(c)).Body.String()), "Base is restored from the snapshot &#34;First&#34;. <a href=")
}

// A crafted address names a snapshot that does not exist: no toast, so no
// made-up text.
func TestRestoredToastNeedsARealSnapshot(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, first, _ := hn.seedTwoSnapshots()
	for _, q := range []url.Values{
		{restoredWorldQuery: {id}, restoredSnapQuery: {"20990101T000000Z"}},
		{restoredWorldQuery: {"../" + id}, restoredSnapQuery: {first.Name}},
		{restoredWorldQuery: {"nope"}, restoredSnapQuery: {first.Name}},
	} {
		if region := toastRegion(hn.get(PathSnapshots+"?"+q.Encode(), withCookie(c)).Body.String()); strings.Contains(region, "is restored") {
			t.Errorf("%v: %q", q, region)
		}
	}
	// A real one with a made-up undo links to the restored snapshot instead.
	q := url.Values{restoredWorldQuery: {id}, restoredSnapQuery: {first.Name}, restoredUndoQuery: {"20990101T000000Z"}}
	region := toastRegion(hn.get(PathSnapshots+"?"+q.Encode(), withCookie(c)).Body.String())
	wantIn(t, "made-up undo", region, `<a href="`+snapshotsPath(id)+`?restored=`+first.Name+`">Open its snapshots</a>`)
}

// restoredURL replaces an old result and keeps the rest of the page's
// address, without its fragment.
func TestRestoredURL(t *testing.T) {
	got := restoredURL("/worlds/a/mods?view=find&restored-snap=old#top", "a", "s1", "s2")
	if want := "/worlds/a/mods?restored-snap=s1&restored-undo=s2&restored-world=a&view=find"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := restoredURL(PathDeleted, "a", "s1", ""); got != PathDeleted+"?restored-snap=s1&restored-world=a" {
		t.Errorf("no undo: %q", got)
	}
}

// Cancel on a confirmation opened with a return goes back there.
func TestRestoreAndRollbackCancelReturn(t *testing.T) {
	if got := (RestorePage{WorldID: "a", Return: PathServer}).SnapshotsPath(); got != PathServer {
		t.Errorf("restore cancel %q", got)
	}
	if got := (RollbackPage{World: world.Summary{ID: "a"}, Return: PathServer}).WorldPath(); got != PathServer {
		t.Errorf("rollback cancel %q", got)
	}
	if got := (RollbackPage{World: world.Summary{ID: "a"}}).WorldPath(); got != worldPath("a") {
		t.Errorf("rollback cancel without a return %q", got)
	}
}

// The unarchived toast links to the world.
func TestUnarchivedToastLinksToTheWorld(t *testing.T) {
	region := toastRegion(pageHTML(t, WorldsPage{Unarchived: &world.Summary{ID: "base", Name: "Base"}}))
	wantIn(t, "worlds list", region, `Base is unarchived. <a href="/worlds/base">Open Base</a>`, `data-drop="unarchived"`)
}

// A LinkMsg is a link in the shown language, and refuses a foreign href as
// Link does.
func TestLinkMsgFormats(t *testing.T) {
	m := i18n.M("worlds.list.unarchived", "name", "Base", "link", i18n.LinkMsg{Href: "/worlds/base", Text: i18n.M("worlds.import.result.open", "world", "<b>")})
	if got := string(i18n.English.FormatHTML(m)); got != `Base is unarchived. <a href="/worlds/base">Open &lt;b&gt;</a>` {
		t.Errorf("html %q", got)
	}
	if got := i18n.English.Format(m); got != "Base is unarchived. Open <b>" {
		t.Errorf("text %q", got)
	}
}

// seedActiveElsewhere makes the active world "Home" first, so the worlds
// seeded after it are not active and restore before the reply (SPEC 6.5).
func (hn *harness) seedActiveElsewhere() {
	hn.t.Helper()
	if _, err := hn.worlds.Create(hn.t.Context(), "Home", "2.0.72", false); err != nil {
		hn.t.Fatal(err)
	}
}
