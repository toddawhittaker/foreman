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
	wantToast(t, "Deleted worlds", body, false, "Deleted the world for good.")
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

// A crafted link cannot claim a world is gone for good: a live world, one
// still listed and an id never used show no message.
func TestDeletedGoneMessageOnlyForAWorldReallyGone(t *testing.T) {
	hn, c, id := deletedSecond(t)
	for _, other := range []string{"base", id, "never-made", "../x"} {
		body := hn.get(PathDeleted+"?"+url.Values{"gone": {other}}.Encode(), withCookie(c)).Body.String()
		if strings.Contains(body, "for good.") && strings.Contains(body, "toast--success") {
			t.Errorf("gone=%s shows the message:\n%s", other, body)
		}
	}
}

// Fail safe: a purge that keeps failing after world-purge was recorded is
// logged when it is retried, not recorded again each hour; the record is
// still written before anything goes.
func TestSweepRecordsAFailingPurgeOnce(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	hn, _, id := deletedSecond(t)
	// Nothing in the world's snapshot folder can be renamed or removed.
	stuck := filepath.Join(hn.worlds.Dirs().Snapshots, id)
	if err := os.Chmod(stuck, 0o500); err != nil { //nolint:gosec // a test folder made read-only on purpose
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o700) }) //nolint:gosec // a test folder, made removable again
	srv := hn.h.(*Handler).srv
	hn.clock.Advance(world.PurgeAfter)
	for range 3 {
		srv.sweepOnce(context.Background(), time.Hour)
		hn.clock.Advance(time.Hour)
	}
	if got := auditsOf(t, hn, AuditWorldPurge); len(got) != 1 {
		t.Errorf("world-purge recorded %d times, want once: %+v", len(got), got)
	}
	if !strings.Contains(hn.logs.String(), "retrying the purge of a deleted world") {
		t.Errorf("the retry was not logged:\n%s", hn.logs)
	}
	if err := os.Chmod(stuck, 0o700); err != nil { //nolint:gosec // a test folder, made removable again
		t.Fatal(err)
	}
	srv.sweepOnce(context.Background(), time.Hour)
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 0 || len(auditsOf(t, hn, AuditWorldPurge)) != 1 {
		t.Errorf("after the fault cleared: snapshots %v, audits %d", snaps, len(auditsOf(t, hn, AuditWorldPurge)))
	}
}

// A purge refused because the world is busy is tried again next hour; it is
// not an error in the log.
func TestSweepDoesNotLogABusyPurgeAsAnError(t *testing.T) {
	hn, _, id := deletedSecond(t)
	unlock, err := hn.worlds.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	hn.clock.Advance(world.PurgeAfter)
	hn.h.(*Handler).srv.sweepOnce(context.Background(), time.Hour)
	if strings.Contains(hn.logs.String(), "purge a deleted world") {
		t.Errorf("a busy purge was logged as an error:\n%s", hn.logs)
	}
	if snaps, _ := hn.worlds.Snapshots(id); len(snaps) != 1 || len(auditsOf(t, hn, AuditWorldPurge)) != 0 {
		t.Errorf("a busy world was purged or recorded: %v", snaps)
	}
}

// SPEC 6.6: the sweep runs once at start, so a deleted world not yet timed
// gets its removal date within seconds, not within the hour.
func TestSweepTimesDeletedWorldsAtStart(t *testing.T) {
	hn, _, id := deletedSecond(t)
	record := filepath.Join(hn.worlds.Dirs().Snapshots, id, world.DeletedFile)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	hn.h.(*Handler).Sweep(ctx, time.Hour)
	if _, err := os.Stat(record); err != nil {
		t.Errorf("not timed at start: %v", err)
	}
}
