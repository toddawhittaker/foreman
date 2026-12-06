package web

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// copySnapshot writes a copy of snapshot from of world id, taken at, with
// its files hard-linked, the way many automatic snapshots of an unchanged
// world look on disk. Retention never runs, so thousands can be made.
func (hn *harness) copySnapshot(id string, from world.Snapshot, at time.Time, seq uint64) world.Snapshot {
	hn.t.Helper()
	dir := filepath.Join(hn.worlds.Dirs().Snapshots, id)
	name := at.UTC().Format("20060102T150405Z")
	err := filepath.WalkDir(filepath.Join(dir, from.Name), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join(dir, from.Name), p)
		to := filepath.Join(dir, name, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o750)
		case rel == world.ManifestFile:
			return nil
		default:
			return os.Link(p, to) //nolint:gosec // a test temp folder the test wrote
		}
	})
	if err != nil {
		hn.t.Fatal(err)
	}
	man := from.Manifest
	man.TakenAt, man.Seq = at.UTC(), seq
	b, err := json.Marshal(man)
	if err != nil {
		hn.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name, world.ManifestFile), b, 0o600); err != nil {
		hn.t.Fatal(err)
	}
	return world.Snapshot{Name: name, Manifest: man}
}

// hidden reads a form's hidden fields from a page.
func hidden(body string) url.Values {
	out := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(body, -1) {
		out.Add(m[1], m[2])
	}
	return out
}

// SPEC 6.12: "Select all automatic" is a rule. Past what one form can name
// (64 KB, about 1,500 snapshots), the list, the confirmation and the delete
// carry the rule, not the names; the shortcut's post answers with a
// redirect, so a reload never posts again; the confirmation says how many
// go, and the delete removes exactly those or nothing.
func TestSelectAllAutomaticWorksPastTheFormLimit(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	// A world id of the longest kind makes each name long.
	id, err := hn.worlds.Create(t.Context(), "The northern iron and copper outpost base", "2.0.72", true)
	if err != nil || len(id) != world.MaxIDLength {
		t.Fatalf("world %q: %v", id, err)
	}
	if err := os.WriteFile(filepath.Join(hn.worlds.Dirs().Worlds, id, "saves", "base.zip"), []byte("save one"), 0o600); err != nil {
		t.Fatal(err)
	}
	manual, err := hn.worlds.TakeSnapshot(id, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	hn.clock.Advance(time.Minute)
	first, err := hn.worlds.AutoSnapshot(id, world.ReasonSwitch, world.LabelBeforeSwitch, "alice")
	if err != nil {
		t.Fatal(err)
	}
	const n = 1600
	autos := []world.Snapshot{first}
	for i := 1; i < n; i++ {
		autos = append(autos, hn.copySnapshot(id, first, first.TakenAt.Add(time.Duration(i)*time.Second), first.Seq+uint64(i)))
	}

	// Every name in one post is more than a form may carry.
	var names []string
	for _, a := range autos {
		names = append(names, ref(id, a.Name))
	}
	if rec := hn.post(PathSnapshotsReview, url.Values{"snap": names}, withCookie(c)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("the test needs more names than a form holds: %d", rec.Code)
	}

	// The shortcut, with one box ticked by hand.
	list := hn.follow(snapshotsPath(id)+"/select", url.Values{"select": {"automatic:" + id}, "snap": {ref(id, manual.Name)}}, c).Body.String()
	if got := len(ticked(list)); got != n+1 {
		t.Fatalf("%d boxes ticked, want %d", got, n+1)
	}
	if !strings.Contains(list, "Select all automatic ticked 1,600 snapshots.") {
		t.Error("the note does not say how many were ticked")
	}
	if !strings.Contains(list, `<input type="hidden" name="rule" value="automatic:`+id+`" disabled data-rule>`) {
		t.Fatal("the list does not carry the rule")
	}
	if strings.Contains(list, `value="`+ref(id, manual.Name)+`" checked data-ruled`) {
		t.Error("the rule claims a manual snapshot")
	}

	// What the script posts: the rule, the hand tick, and one box unticked.
	skipped := autos[5]
	form := url.Values{"rule": {"automatic:" + id}, "skip": {ref(id, skipped.Name)}, "snap": {ref(id, manual.Name)}, "world": {id}}
	if len(form.Encode()) > 2048 {
		t.Fatalf("the post is %d bytes", len(form.Encode()))
	}
	rec := hn.post(PathSnapshotsReview, form, withCookie(c))
	review := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(review, "<h1>Delete 1,600 snapshots?</h1>") {
		t.Fatalf("status %d, the confirmation does not count %d:\n%s", rec.Code, n, review[strings.Index(review, "<main"):][:3000])
	}
	confirm := hidden(review)
	if confirm.Get("rule") != "automatic:"+id || confirm.Get("fingerprint") == "" || len(confirm["snap"]) != 1 || len(confirm["skip"]) != 1 {
		t.Fatalf("the confirmation posts %v", confirm)
	}
	if size := len(confirm.Encode()); size > 2048 {
		t.Fatalf("the confirmation posts %d bytes", size)
	}

	deletes := func() int {
		list, err := hn.store.ListAudit(t.Context(), store.AuditFilter{Limit: 2 * n})
		if err != nil {
			t.Fatal(err)
		}
		k := 0
		for _, e := range list {
			if e.Action == AuditSnapshotDelete {
				k++
			}
		}
		return k
	}

	// A snapshot records when it began, and is listed only once its copy
	// lands, so a slow one can land after the confirmation with a time
	// older than the ones it counted. The rule now selects another set: nothing is
	// deleted, and the confirmation is shown again with the new count.
	late := hn.copySnapshot(id, first, first.TakenAt.Add(-30*time.Second), first.Seq+n)
	rec = hn.post(PathSnapshotsDelete, confirm, withCookie(c))
	again := rec.Body.String()
	if rec.Code != http.StatusConflict || !strings.Contains(again, "<h1>Delete 1,601 snapshots?</h1>") ||
		!strings.Contains(again, "The automatic snapshots changed since you saw this page, so nothing was deleted.") {
		t.Fatalf("status %d, a changed selection is not shown again:\n%s", rec.Code, again[strings.Index(again, "<main"):][:3000])
	}
	if got := deletes(); got != 0 {
		t.Fatalf("%d snapshots deleted from a changed selection", got)
	}
	confirm = hidden(again)

	hn.wantRedirect(hn.post(PathSnapshotsDelete, confirm, withCookie(c)), snapshotsPath(id)+fmt.Sprintf("?removed=%d", n+1))
	left, err := hn.worlds.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Name != skipped.Name {
		t.Errorf("left %+v, want only the unticked one", left)
	}
	if late.Name == "" {
		t.Fatal("no late snapshot")
	}
	// The rule's 1,600 and the manual one ticked by hand, one entry each.
	if got := deletes(); got != n+1 {
		t.Errorf("%d audit entries, want %d", got, n+1)
	}

	// The same confirmation again finds the rule's snapshots gone and the
	// hand-ticked one deleted already: it ends on the Done page.
	hn.wantRedirect(hn.post(PathSnapshotsDelete, confirm, withCookie(c)), snapshotsPath(id)+"?removed=1")
	if got := deletes(); got != n+1 {
		t.Errorf("a resubmit was audited: %d entries", got)
	}
}

// SPEC 6.12, 17.17: a kept selection is the user's own; an unknown,
// expired or another user's token ticks nothing.
func TestKeptSelectionIsTheUsersOwn(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id := hn.seedSnapshotWorld()
	snap, err := hn.worlds.TakeSnapshot(id, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	rec := hn.post(PathSnapshots+"/select", url.Values{"select": {"automatic"}, "snap": {ref(id, snap.Name)}}, withCookie(c))
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, PathSnapshots+"?sel=") {
		t.Fatalf("got %d to %q", rec.Code, loc)
	}
	if got := ticked(hn.get(loc, withCookie(c)).Body.String()); len(got) != 1 {
		t.Errorf("the user's own selection ticks %v", got)
	}
	hn.addUser("bob", testPassword)
	other := sessionCookie(hn.post(PathSignIn, signInForm("bob", testPassword)))
	if got := ticked(hn.get(loc, withCookie(other)).Body.String()); len(got) != 0 {
		t.Errorf("another user's selection ticks %v", got)
	}
	if got := ticked(hn.get(PathSnapshots+"?sel=nope", withCookie(c)).Body.String()); len(got) != 0 {
		t.Errorf("an unknown token ticks %v", got)
	}
	hn.clock.Advance(selectionTTL)
	if got := ticked(hn.get(loc, withCookie(c)).Body.String()); len(got) != 0 {
		t.Errorf("an expired selection ticks %v", got)
	}
}

func TestSelectionStoreIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	st := newSelectionStore(func() time.Time { return now })
	var mine []string
	for range maxSelectionsPerUser + 3 {
		mine = append(mine, st.keep(1, keptSelection{}))
	}
	if _, ok := st.get(mine[0], 1); ok {
		t.Error("the user's oldest selection was kept past the per-user cap")
	}
	if _, ok := st.get(mine[len(mine)-1], 1); !ok {
		t.Error("the newest selection is gone")
	}
	for u := range int64(maxSelections) {
		st.keep(100+u, keptSelection{})
	}
	if len(st.order) > maxSelections {
		t.Errorf("%d selections kept, cap %d", len(st.order), maxSelections)
	}
}

// The fingerprint names a set: the same snapshots in any order match, and
// one more or one other does not.
func TestFingerprintNamesASet(t *testing.T) {
	a := world.SnapshotRef{WorldID: "base", Name: "20261205T100000Z"}
	b := world.SnapshotRef{WorldID: "base", Name: "20261205T100001Z"}
	c := world.SnapshotRef{WorldID: "other", Name: "20261205T100000Z"}
	if fingerprint([]world.SnapshotRef{a, b}) != fingerprint([]world.SnapshotRef{b, a}) {
		t.Error("the order changes the fingerprint")
	}
	for _, other := range [][]world.SnapshotRef{{a}, {a, b, c}, {a, c}, nil} {
		if fingerprint(other) == fingerprint([]world.SnapshotRef{a, b}) {
			t.Errorf("%v has the same fingerprint as {a, b}", other)
		}
	}
}
