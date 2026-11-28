package web

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// deletedSecond is a harness with alice signed in and the world "Second"
// deleted, returning its id.
func deletedSecond(t *testing.T) (*harness, *http.Cookie, string) {
	t.Helper()
	hn := newHarness(t, nil)
	c := hn.signIn()
	_, id := hn.seedTwo()
	if err := hn.worlds.Delete(context.Background(), id, "Second", "alice"); err != nil {
		t.Fatal(err)
	}
	return hn, c, id
}

func auditsOf(t *testing.T, hn *harness, action string) []store.AuditEntry {
	t.Helper()
	list, err := hn.store.ListAudit(context.Background(), store.AuditFilter{Limit: 100, Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// SPEC 5.10, 12.9: Delete for good opens a confirmation that names the
// world, its snapshots and their size, says it cannot be undone and asks for
// the name; with the name it removes every snapshot, records
// world-delete-for-good first, and the world leaves Deleted worlds.
func TestDeleteForGood(t *testing.T) {
	hn, c, id := deletedSecond(t)
	list := hn.get(PathDeleted, withCookie(c)).Body.String()
	if !strings.Contains(list, `href="`+deleteForGoodPath(id)+`"`) {
		t.Fatalf("Deleted worlds has no Delete for good link:\n%s", list)
	}

	form := html.UnescapeString(hn.get(deleteForGoodPath(id), withCookie(c)).Body.String())
	for _, want := range []string{`Delete the world "Second" for good?`, "Delete its 1 snapshot (", "snapshots/" + id,
		"You cannot undo this.", "Type the world's name to confirm", `name="confirm_name"`} {
		if !strings.Contains(form, want) {
			t.Errorf("confirmation lacks %q:\n%s", want, form)
		}
	}

	rec := hn.post(deleteForGoodPath(id), url.Values{"confirm_name": {"second"}}, withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Type Second exactly, or cancel") {
		t.Errorf("wrong name: %d\n%s", rec.Code, rec.Body)
	}
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 1 || len(auditsOf(t, hn, AuditWorldDeleteForGood)) != 0 {
		t.Fatalf("a wrong name removed something or was recorded: %v", snaps)
	}

	rec = hn.post(deleteForGoodPath(id), url.Values{"confirm_name": {"Second"}}, withCookie(c))
	hn.wantRedirect(rec, PathDeleted+"?gone="+id)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 0 {
		t.Errorf("snapshots left: %v", snaps)
	}
	if _, err := os.Stat(filepath.Join(hn.worlds.Dirs().Snapshots, id, world.DeletedFile)); !os.IsNotExist(err) {
		t.Errorf("the delete time stayed: %v", err)
	}
	got := auditsOf(t, hn, AuditWorldDeleteForGood)
	if len(got) != 1 || got[0].Username != "alice" || got[0].WorldID != id || got[0].Detail != "Second: requested; snapshots: 1" {
		t.Errorf("audit: %+v", got)
	}
	body := hn.get(rec.Header().Get("Location"), withCookie(c)).Body.String()
	wantToast(t, "Deleted worlds", body, false, "Deleted the world "+id+" for good.")
	if !strings.Contains(body, "No deleted worlds") {
		t.Errorf("the world is still listed:\n%s", body)
	}
	// Submitting again finds nothing to delete.
	if rec := hn.post(deleteForGoodPath(id), url.Values{"confirm_name": {"Second"}}, withCookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("again: %d", rec.Code)
	}
}

// SPEC 5.10: only a deleted world can be deleted for good; a live world, an
// unknown id and a busy world are refused and keep everything.
func TestDeleteForGoodRefusals(t *testing.T) {
	hn, c, id := deletedSecond(t)
	for _, p := range []string{deleteForGoodPath("base"), deleteForGoodPath("nope"), deleteForGoodPath("Not-An-ID")} {
		if rec := hn.get(p, withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", p, rec.Code)
		}
	}
	if rec := hn.post(deleteForGoodPath("base"), url.Values{"confirm_name": {"Base"}}, withCookie(c)); rec.Code != http.StatusNotFound {
		t.Errorf("live world: %d", rec.Code)
	}
	unlock, err := hn.worlds.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	rec := hn.post(deleteForGoodPath(id), url.Values{"confirm_name": {"Second"}}, withCookie(c))
	unlock()
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "nother operation is running") {
		t.Errorf("busy: %d\n%s", rec.Code, rec.Body)
	}
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 1 || len(auditsOf(t, hn, AuditWorldDeleteForGood)) != 0 {
		t.Errorf("a refusal removed something or was recorded: %v", snaps)
	}
}

// SPEC 12.9: when world-delete-for-good cannot be recorded nothing goes.
func TestDeleteForGoodRefusedWithoutAuditRecord(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()
	if err := r.worlds.Delete(context.Background(), id, "Second", "alice"); err != nil {
		t.Fatal(err)
	}
	breakAuditLog(t)
	if rec := r.post(deleteForGoodPath(id), url.Values{"confirm_name": {"Second"}}, withCookie(r.cookie)); rec.Code != http.StatusInternalServerError {
		t.Errorf("without the audit log: %d", rec.Code)
	}
	if snaps, _ := r.worlds.Snapshots(id); len(snaps) != 1 {
		t.Errorf("snapshots went without their audit record: %v", snaps)
	}
}

// SPEC 6.6, 12.9: the hourly sweep removes a deleted world's snapshots 30
// days after the delete, not before, recording world-purge as Foreman.
func TestSweepPurgesDeletedWorldsAfterThirtyDays(t *testing.T) {
	hn, _, id := deletedSecond(t)
	srv := hn.h.(*Handler).srv
	hn.clock.Advance(world.PurgeAfter - time.Second)
	srv.sweepOnce(context.Background(), time.Hour)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 1 || len(auditsOf(t, hn, AuditWorldPurge)) != 0 {
		t.Fatalf("purged before 30 days: %v", snaps)
	}
	hn.clock.Advance(time.Second)
	srv.sweepOnce(context.Background(), time.Hour)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 0 {
		t.Errorf("snapshots left at 30 days: %v", snaps)
	}
	got := auditsOf(t, hn, AuditWorldPurge)
	if len(got) != 1 || got[0].Username != "Foreman" || got[0].WorldID != id || got[0].Detail != "Second: requested; snapshots: 1" {
		t.Errorf("audit: %+v", got)
	}
	if d, _ := hn.worlds.Deleted(); len(d) != 0 {
		t.Errorf("still listed: %v", d)
	}
}

// SPEC 6.6: a world deleted before Foreman recorded delete times gets 30
// days from when Foreman first sees it, so an upgrade never purges at once.
func TestSweepGivesLegacyDeletedWorldsThirtyDays(t *testing.T) {
	hn, _, id := deletedSecond(t)
	if err := os.Remove(filepath.Join(hn.worlds.Dirs().Snapshots, id, world.DeletedFile)); err != nil {
		t.Fatal(err)
	}
	hn.clock.Advance(365 * 24 * time.Hour)
	srv := hn.h.(*Handler).srv
	srv.sweepOnce(context.Background(), time.Hour)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 1 {
		t.Fatalf("a legacy world was purged on first sight: %v", snaps)
	}
	hn.clock.Advance(world.PurgeAfter)
	srv.sweepOnce(context.Background(), time.Hour)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 0 {
		t.Errorf("not purged 30 days after first sight: %v", snaps)
	}
}
