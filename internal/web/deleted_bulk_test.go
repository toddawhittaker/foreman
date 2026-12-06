package web

import (
	"context"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// deletedRig is a live server on the fake game with alice signed in, the
// active world Base, and the worlds Second and Third deleted.
type deletedRig struct {
	*gameRig
	base, second, third string
}

func newDeletedRig(t *testing.T) *deletedRig {
	t.Helper()
	g := newGameRig(t)
	r := &deletedRig{gameRig: g}
	r.base, r.second = g.seedTwo()
	third, err := g.worlds.Create(context.Background(), "Third", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g.worlds.Dirs().Worlds, third, "saves", "third.zip"), []byte("third"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.third = third
	for _, w := range []struct{ id, name string }{{r.second, "Second"}, {third, "Third"}} {
		if err := g.worlds.Delete(context.Background(), w.id, w.name, "alice"); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// newest is the newest snapshot of world id: for a deleted world, "Before delete".
func (r *deletedRig) newest(id string) world.Snapshot {
	r.t.Helper()
	list, err := r.worlds.Snapshots(id)
	if err != nil || len(list) == 0 {
		r.t.Fatalf("snapshots of %s: %v %v", id, list, err)
	}
	return list[0]
}

func (r *deletedRig) auditsOf(action string) []store.AuditEntry {
	r.t.Helper()
	return auditsOf(r.t, r.harness, action)
}

func (r *deletedRig) live(id string) bool {
	_, err := os.Stat(filepath.Join(r.worlds.Dirs().Worlds, id))
	return err == nil
}

// breakSnapshot removes a save from a world's newest snapshot, so restoring
// it fails as a damaged snapshot.
func (r *deletedRig) breakSnapshot(id string) {
	r.t.Helper()
	dir := filepath.Join(r.worlds.Dirs().Snapshots, id, r.newest(id).Name)
	removed := false
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || removed || d.IsDir() || !strings.HasSuffix(p, ".zip") {
			return err
		}
		removed = true
		return os.Remove(p) //nolint:gosec // a test temp folder
	})
	if err != nil || !removed {
		r.t.Fatalf("break the snapshot of %s: %v (removed %v)", id, err, removed)
	}
}

func tickedWorlds(ids ...string) url.Values { return url.Values{fieldTicked: ids} }

// Decision 1 (2026-11-28), DESIGN 8.3: each world's panel has a tick box
// named by the world, and Delete for good is a red button at the end of its
// title row; a restore from here returns here.
func TestDeletedPageTicksAndTitleRow(t *testing.T) {
	hn, c, id := deletedSecond(t)
	body := hn.get(PathDeleted, withCookie(c)).Body.String()
	snap, _ := hn.worlds.Snapshots(id)
	wantIn(t, "deleted worlds", body,
		`<form method="post" action="`+PathDeletedRestoreReview+`" class="panels" novalidate>`,
		`formaction="`+PathDeletedForgetReview+`" data-needs-tick="world"`,
		`<label class="deleted-world__tick"><input type="checkbox" name="world" value="`+id+`"><span class="visually-hidden" translate="no">Second</span></label>`,
		`<h2 id="world-`+id+`">Second</h2>`,
		`<a class="button button--danger deleted-world__forget" href="`+deleteForGoodPath(id)+`">Delete for good`,
		`href="`+restorePath(id, snap[0].Name)+`?return=%2Fdeleted"`)
	head := between(body, `class="section-head deleted-world__head"`, `</div>`+"\n    <p class=\"deleted-world__purge\">")
	if !strings.Contains(head, "button--danger") {
		t.Errorf("Delete for good is not in the title row:\n%s", head)
	}
	// The selection bar comes before the first world's box.
	if strings.Index(body, "data-select-bar") > strings.Index(body, `class="deleted-world__tick"`) {
		t.Error("the selection bar comes after the first box")
	}
}

// Decision 3 and 4 (2026-11-28), SPEC 6.5: a restore begun on Deleted worlds
// comes back there, recorded as restore, with a toast that names the
// snapshot and links the world.
func TestDeletedSingleRestoreReturnsToDeletedWorlds(t *testing.T) {
	r := newDeletedRig(t)
	snap := r.newest(r.second)
	path := withReturn(restorePath(r.second, snap.Name), PathDeleted)
	form := r.get(path)
	wantIn(t, "confirmation", form, `<a href="/deleted">`)
	rep := r.post(path, url.Values{})
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, PathDeleted+"?") {
		t.Fatalf("restore: %d to %q\n%s", rep.StatusCode, loc, rep.body)
	}
	if !r.live(r.second) {
		t.Fatal("Second was not restored")
	}
	if got := r.auditsOf(game.AuditRestore); len(got) != 1 || got[0].WorldID != r.second || got[0].Username != "alice" {
		t.Errorf("restore audit: %+v", got)
	}
	wantIn(t, "deleted worlds", toastRegion(r.get(loc)),
		`Second is restored from the snapshot &#34;Before delete&#34;. <a href="`+worldPath(r.second)+`">Open Second</a>`,
		`data-drop="restored-world restored-snap restored-undo"`)
}

// SPEC 5.10, 6.5: the single restore page confirmed a deleted world, so
// its restore acts only on a deleted world. Another admin restores the same
// world just before this request takes the world's lock: this one is then
// refused under the lock, and only the other's restore is done and
// recorded.
func TestDeletedSingleRestoreRefusesAWorldRestoredMeanwhile(t *testing.T) {
	r := newDeletedRig(t)
	snap := r.newest(r.second)
	other := true
	r.worlds.SetLockYield(func(id string) func() {
		if id == r.second && other {
			other = false
			if _, err := r.ctrl.Restore(context.Background(), id, game.Actor{Username: "bob"}, snap.Name, game.StopOptions{}); err != nil {
				t.Errorf("the other admin's restore: %v", err)
			}
		}
		return func() {}
	})
	rep := r.post(restorePath(r.second, snap.Name), url.Values{})
	if rep.StatusCode == http.StatusSeeOther {
		t.Errorf("restore: %d to %q, want it refused", rep.StatusCode, rep.Header.Get("Location"))
	}
	if other {
		t.Fatal("the restore never took the world's lock")
	}
	if got := r.auditsOf(game.AuditRestore); len(got) != 1 || got[0].Username != "bob" {
		t.Errorf("restore audit %+v, want only the other admin's", got)
	}
}

// Decision 2 (2026-11-28): Restore on the ticked worlds confirms them all
// on one page, naming the snapshot each comes back from, and leaves out a
// live world or a value that is not an id.
func TestDeletedBulkRestore(t *testing.T) {
	r := newDeletedRig(t)
	sec, thr := r.newest(r.second), r.newest(r.third)
	page := r.post(PathDeletedRestoreReview, tickedWorlds(r.second, r.third, r.base, "../x", r.second))
	if page.StatusCode != http.StatusOK {
		t.Fatalf("review: %d\n%s", page.StatusCode, page.body)
	}
	text := html.UnescapeString(page.body)
	wantIn(t, "review", text, "Restore 2 deleted worlds?", `<strong>Second</strong>, from the snapshot "Before delete" taken`,
		`<strong>Third</strong>, from the snapshot`, `action="`+PathDeletedRestore+`"`,
		`name="world" value="`+refValue(r.second, sec.Name)+`"`, `name="world" value="`+refValue(r.third, thr.Name)+`"`,
		`<a href="/deleted">Cancel, keep them deleted</a>`, "Restore 2 worlds</button>")
	if strings.Contains(text, `value="base`) || strings.Contains(text, "<strong>Base</strong>") {
		t.Errorf("the live world is listed:\n%s", text)
	}
	if r.live(r.second) || r.live(r.third) {
		t.Fatal("the review restored something")
	}

	rep := r.post(PathDeletedRestore, tickedWorlds(refValue(r.second, sec.Name), refValue(r.third, thr.Name)))
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, PathDeleted+"?") {
		t.Fatalf("restore: %d to %q\n%s", rep.StatusCode, loc, rep.body)
	}
	if !r.live(r.second) || !r.live(r.third) {
		t.Fatal("not both restored")
	}
	if got := r.auditsOf(game.AuditRestore); len(got) != 2 {
		t.Errorf("restore audits: %+v", got)
	}
	toasts := toastRegion(r.get(loc))
	wantIn(t, "toasts", toasts,
		`Second is restored from the snapshot &#34;Before delete&#34;. <a href="`+worldPath(r.second)+`">Open Second</a>`,
		`Third is restored from the snapshot &#34;Before delete&#34;. <a href="`+worldPath(r.third)+`">Open Third</a>`,
		`data-drop="restored"`)
}

// Decision 2 (2026-11-28): one world whose snapshot is damaged fails, the
// other is still restored, and Deleted worlds shows both results.
func TestDeletedBulkRestoreOneFails(t *testing.T) {
	r := newDeletedRig(t)
	sec, thr := r.newest(r.second), r.newest(r.third)
	r.breakSnapshot(r.second)
	rep := r.post(PathDeletedRestore, tickedWorlds(refValue(r.second, sec.Name), refValue(r.third, thr.Name)))
	if rep.StatusCode != http.StatusConflict {
		t.Fatalf("restore: %d\n%s", rep.StatusCode, rep.body)
	}
	if r.live(r.second) || !r.live(r.third) {
		t.Fatalf("Second live %v, Third live %v", r.live(r.second), r.live(r.third))
	}
	toasts := toastRegion(rep.body)
	wantIn(t, "results", toasts, `class="toast toast--error"`, "Second was not restored. ",
		`Third is restored from the snapshot &#34;Before delete&#34;. <a href="`+worldPath(r.third)+`">Open Third</a>`)
	// The page is Deleted worlds, still listing Second.
	wantIn(t, "page", rep.body, `<h2 id="world-`+r.second+`">`)
}

// Security: a Restore post restores only deleted worlds. A live world's
// snapshot, an archived world's and a value that names no snapshot are
// refused, and each refusal says so; nothing is restored for them.
func TestDeletedBulkRestoreRefusesWorldsNotDeleted(t *testing.T) {
	r := newDeletedRig(t)
	ctx := context.Background()
	baseSnap, err := r.worlds.TakeSnapshot(r.base, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	arch, err := r.worlds.Create(ctx, "Kept", "2.0.72", false)
	if err != nil {
		t.Fatal(err)
	}
	archSnap, err := r.worlds.TakeSnapshot(arch, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.worlds.SetArchived(ctx, arch, true); err != nil {
		t.Fatal(err)
	}
	before := len(r.auditsOf(game.AuditRestore))
	rep := r.post(PathDeletedRestore, tickedWorlds(refValue(r.base, baseSnap.Name), refValue(arch, archSnap.Name), r.second+"/../x"))
	if rep.StatusCode != http.StatusConflict {
		t.Fatalf("restore: %d\n%s", rep.StatusCode, rep.body)
	}
	wantIn(t, "refusals", toastRegion(rep.body), "Base was not restored. It is no longer under Deleted worlds",
		"Kept was not restored. It is no longer under Deleted worlds")
	for _, id := range []string{r.base, arch} {
		if list, _ := r.worlds.Snapshots(id); len(list) != 1 {
			t.Errorf("%s was restored: %+v", id, list)
		}
	}
	if r.live(r.second) || len(r.auditsOf(game.AuditRestore)) != before {
		t.Error("a refused restore was done or recorded")
	}
	// Nothing ticked at all is refused before anything happens.
	if rep := r.post(PathDeletedRestore, tickedWorlds("../x")); rep.StatusCode != http.StatusBadRequest {
		t.Errorf("nothing ticked: %d", rep.StatusCode)
	}
}

// Decision 2 (2026-11-28), SPEC 5.10, 12.9: Delete for good on the ticked
// worlds lists them all with the single page's danger words, asks for the
// number of worlds, records world-delete-for-good for each before its
// snapshots go, and returns to Deleted worlds with a toast.
func TestDeletedBulkDeleteForGood(t *testing.T) {
	r := newDeletedRig(t)
	page := r.post(PathDeletedForgetReview, tickedWorlds(r.second, r.third, r.base))
	text := html.UnescapeString(page.body)
	wantIn(t, "review", text, "Delete 2 worlds for good?", "<strong>Second</strong>: its 1 snapshot (", "snapshots/"+r.second,
		"<strong>Third</strong>: its 1 snapshot (", "snapshots/"+r.third, "You cannot undo this. These worlds can no longer be restored.",
		"Type the number of worlds to confirm", `name="confirm_count"`, `action="`+PathDeletedForget+`"`,
		`name="world" value="`+r.second+`"`, `name="world" value="`+r.third+`"`, `<a href="/deleted">Cancel, keep the snapshots</a>`,
		`class="button button--danger">Delete for good</button>`)
	if strings.Contains(text, `value="`+r.base+`"`) {
		t.Errorf("the live world is listed:\n%s", text)
	}

	rep := r.post(PathDeletedForget, url.Values{fieldTicked: {r.second, r.third}, fieldConfirmCount: {"1"}})
	if rep.StatusCode != http.StatusBadRequest || !strings.Contains(rep.body, "Type 2 exactly, or cancel") {
		t.Errorf("wrong count: %d\n%s", rep.StatusCode, rep.body)
	}
	if len(r.auditsOf(AuditWorldDeleteForGood)) != 0 || len(r.newest(r.second).Name) == 0 {
		t.Fatal("a wrong count removed something or was recorded")
	}

	rep = r.post(PathDeletedForget, url.Values{fieldTicked: {r.second, r.third}, fieldConfirmCount: {" 2 "}})
	loc := rep.Header.Get("Location")
	if rep.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, PathDeleted+"?") {
		t.Fatalf("delete: %d to %q\n%s", rep.StatusCode, loc, rep.body)
	}
	for _, id := range []string{r.second, r.third} {
		if list, _ := r.worlds.Snapshots(id); len(list) != 0 {
			t.Errorf("%s keeps snapshots: %v", id, list)
		}
	}
	got := r.auditsOf(AuditWorldDeleteForGood)
	if len(got) != 2 || got[0].Username != "alice" {
		t.Errorf("audits: %+v", got)
	}
	body := r.get(loc)
	wantToast(t, "Deleted worlds", body, false, "Deleted 2 worlds for good.")
	// A repeated id is counted once.
	wantToast(t, "repeated id", r.get(PathDeleted+"?gone="+r.second+"&gone="+r.second), false, "Deleted the world for good.")
	wantIn(t, "list", body, "No deleted worlds")
}

// Security: a Delete for good post deletes only deleted worlds, and only
// when the typed number is every world it posts (or, for one, its name), so a world added to the
// form after the page listed them stops the whole delete.
func TestDeletedBulkDeleteForGoodRefusesTamperedForms(t *testing.T) {
	r := newDeletedRig(t)
	for _, form := range []url.Values{
		{fieldTicked: {r.base}, fieldConfirmCount: {"1"}},
		{fieldTicked: {"../x", "Not-An-ID"}, fieldConfirmCount: {"2"}},
		// The page listed one world; a second was added to the form.
		{fieldTicked: {r.second, r.third}, fieldConfirmCount: {"1"}},
		// A live world added: two posted, one deleted.
		{fieldTicked: {r.second, r.base}, fieldConfirmCount: {"1"}},
		{fieldTicked: {r.second, r.base}, fieldConfirmCount: {"2"}},
		{fieldTicked: {r.second, r.base}, fieldConfirmName: {"Second"}},
		// One world asks for its name, not the count.
		{fieldTicked: {r.second}, fieldConfirmCount: {"1"}},
	} {
		if rep := r.post(PathDeletedForget, form); rep.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", form, rep.StatusCode)
		}
	}
	if !r.live(r.base) || len(r.auditsOf(AuditWorldDeleteForGood)) != 0 {
		t.Fatal("a tampered form removed or recorded something")
	}
	for _, id := range []string{r.second, r.third} {
		if list, _ := r.worlds.Snapshots(id); len(list) != 1 {
			t.Errorf("%s lost snapshots: %v", id, list)
		}
	}
}

// Decision 2 (2026-11-28): a world held by another operation stays, the
// other is deleted for good, and Deleted worlds says both.
func TestDeletedBulkDeleteForGoodOneFails(t *testing.T) {
	r := newDeletedRig(t)
	unlock, err := r.worlds.Lock(r.second)
	if err != nil {
		t.Fatal(err)
	}
	rep := r.post(PathDeletedForget, url.Values{fieldTicked: {r.second, r.third}, fieldConfirmCount: {"2"}})
	unlock()
	if rep.StatusCode != http.StatusConflict {
		t.Fatalf("delete: %d\n%s", rep.StatusCode, rep.body)
	}
	toasts := toastRegion(rep.body)
	wantIn(t, "results", toasts, "Deleted the world for good.", "Second was not deleted for good. Another operation is running")
	if list, _ := r.worlds.Snapshots(r.second); len(list) != 1 {
		t.Errorf("Second lost snapshots: %v", list)
	}
	if list, _ := r.worlds.Snapshots(r.third); len(list) != 0 {
		t.Errorf("Third keeps snapshots: %v", list)
	}
	if got := r.auditsOf(AuditWorldDeleteForGood); len(got) != 1 || got[0].WorldID != r.third {
		t.Errorf("audits: %+v", got)
	}
}

// SPEC 12.9: when world-delete-for-good cannot be recorded nothing goes.
func TestDeletedBulkDeleteForGoodNeedsTheAuditRecord(t *testing.T) {
	r := newDeletedRig(t)
	breakAuditLog(t)
	rep := r.post(PathDeletedForget, url.Values{fieldTicked: {r.second, r.third}, fieldConfirmCount: {"2"}})
	if rep.StatusCode != http.StatusInternalServerError {
		t.Errorf("without the audit log: %d", rep.StatusCode)
	}
	for _, id := range []string{r.second, r.third} {
		if list, _ := r.worlds.Snapshots(id); len(list) != 1 {
			t.Errorf("%s lost snapshots without their record: %v", id, list)
		}
	}
}

// Nothing ticked: each review says so and changes nothing; a crafted link
// claims no restore and no delete it did not see.
func TestDeletedBulkNothingTickedAndCraftedLinks(t *testing.T) {
	r := newDeletedRig(t)
	for _, p := range []string{PathDeletedRestoreReview, PathDeletedForgetReview} {
		rep := r.post(p, tickedWorlds(r.base))
		if rep.StatusCode != http.StatusBadRequest || !strings.Contains(rep.body, "Nothing is ticked.") {
			t.Errorf("%s: %d\n%s", p, rep.StatusCode, rep.body)
		}
	}
	q := url.Values{restoredManyQuery: {refValue(r.second, r.newest(r.second).Name), "x/y"}, goneManyQuery: {r.third, r.base, "never"}}
	if toasts := toastRegion(r.get(PathDeleted + "?" + q.Encode())); strings.Contains(toasts, "toast--success") {
		t.Errorf("a crafted link shows a result: %s", toasts)
	}
}

// Past maxNamedRestores, one toast counts the restored worlds and links the
// world list, so the toasts do not fill the window.
func TestDeletedManyRestoresShareOneToast(t *testing.T) {
	r := newDeletedRig(t)
	refs := []world.SnapshotRef{{WorldID: r.base, Name: "x"}}
	for _, name := range []string{"Fourth", "Fifth", "Sixth", "Seventh"} {
		id, err := r.worlds.Create(context.Background(), name, "2.0.72", false)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := r.worlds.TakeSnapshot(id, "Mine", "alice")
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, world.SnapshotRef{WorldID: id, Name: snap.Name})
	}
	srv := r.h.(*Handler).srv
	got := srv.restoredToasts(context.Background(), refs, nil)
	if len(got) != 1 || !strings.HasPrefix(english(got[0].Text), "4 worlds are restored. ") ||
		got[0].Text.Args["link"].(i18n.LinkMsg).Href != PathWorlds {
		t.Errorf("toasts: %+v", got)
	}
}

// Decision (2026-11-28), SPEC 5.10: with one world ticked, bulk Delete for
// good asks for its typed name, as the single page does; a wrong name
// deletes nothing and shows the page again with the field's error.
func TestDeletedBulkDeleteForGoodOneWorldAsksItsName(t *testing.T) {
	r := newDeletedRig(t)
	page := html.UnescapeString(r.post(PathDeletedForgetReview, tickedWorlds(r.second, r.base)).body)
	wantIn(t, "review", page, "Delete 1 world for good?", "Type the world's name to confirm", `name="confirm_name"`)
	if strings.Contains(page, `name="confirm_count"`) {
		t.Errorf("one world asks for the count:\n%s", page)
	}
	rep := r.post(PathDeletedForget, url.Values{fieldTicked: {r.second}, fieldConfirmName: {"second"}})
	if rep.StatusCode != http.StatusBadRequest || !strings.Contains(rep.body, "Type Second exactly, or cancel") ||
		!strings.Contains(rep.body, `id="confirm-name-error"`) || !strings.Contains(rep.body, `value="second"`) {
		t.Errorf("wrong name: %d\n%s", rep.StatusCode, rep.body)
	}
	if list, _ := r.worlds.Snapshots(r.second); len(list) != 1 || len(r.auditsOf(AuditWorldDeleteForGood)) != 0 {
		t.Fatal("a wrong name removed or recorded something")
	}
	rep = r.post(PathDeletedForget, url.Values{fieldTicked: {r.second}, fieldConfirmName: {"Second"}})
	if rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete: %d\n%s", rep.StatusCode, rep.body)
	}
	wantToast(t, "Deleted worlds", r.get(rep.Header.Get("Location")), false, "Deleted the world for good.")
	if list, _ := r.worlds.Snapshots(r.second); len(list) != 0 || len(r.auditsOf(AuditWorldDeleteForGood)) != 1 {
		t.Errorf("not deleted for good: %v", list)
	}
}

// A form that posts two ids when only one is still a deleted world asks for
// that world's name, so its error is the name's, and nothing goes.
func TestDeletedBulkDeleteForGoodExtraIDAsksTheName(t *testing.T) {
	r := newDeletedRig(t)
	rep := r.post(PathDeletedForget, url.Values{fieldTicked: {r.second, r.base}, fieldConfirmName: {"Second"}})
	body := html.UnescapeString(rep.body)
	if rep.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Type Second exactly, or cancel") || strings.Contains(body, "type the count") {
		t.Errorf("extra id: %d\n%s", rep.StatusCode, body)
	}
	if list, _ := r.worlds.Snapshots(r.second); len(list) != 1 || len(r.auditsOf(AuditWorldDeleteForGood)) != 0 {
		t.Fatal("a form with an extra id removed or recorded something")
	}
}
