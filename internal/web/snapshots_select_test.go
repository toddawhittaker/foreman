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
// carry the rule, not the names; each post answers with a redirect, so a
// reload never posts again; the confirmation says how many go, and a
// snapshot taken after it stays.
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
	rec := hn.follow(PathSnapshotsReview, form, c)
	review := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(review, "<h1>Delete 1,600 snapshots?</h1>") {
		t.Fatalf("status %d, the confirmation does not count %d:\n%s", rec.Code, n, review[strings.Index(review, "<main"):][:3000])
	}
	confirm := hidden(review)
	if confirm.Get("rule") != "automatic:"+id || confirm.Get("before") == "" || len(confirm["snap"]) != 1 || len(confirm["skip"]) != 1 {
		t.Fatalf("the confirmation posts %v", confirm)
	}
	if size := len(confirm.Encode()); size > 2048 {
		t.Fatalf("the confirmation posts %d bytes", size)
	}

	// An automatic snapshot taken between the confirmation and the delete
	// was not counted, so it stays.
	newer := hn.copySnapshot(id, first, autos[n-1].TakenAt.Add(time.Minute), first.Seq+n)
	hn.wantRedirect(hn.post(PathSnapshotsDelete, confirm, withCookie(c)), snapshotsPath(id)+fmt.Sprintf("?removed=%d", n))
	left, err := hn.worlds.Snapshots(id)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, s := range left {
		kept = append(kept, s.Name)
	}
	if len(kept) != 2 || !strings.Contains(strings.Join(kept, " "), skipped.Name) || !strings.Contains(strings.Join(kept, " "), newer.Name) {
		t.Errorf("left %v, want the unticked one and the newer one", kept)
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
	// The rule's 1,599 and the manual one ticked by hand, one entry each.
	if got := deletes(); got != n {
		t.Errorf("%d audit entries, want %d", got, n)
	}

	// The same confirmation again finds the rule's snapshots gone and the
	// hand-ticked one deleted already: it ends on the Done page.
	hn.wantRedirect(hn.post(PathSnapshotsDelete, confirm, withCookie(c)), snapshotsPath(id)+"?removed=1")
	if got := deletes(); got != n {
		t.Errorf("a resubmit was audited: %d entries", got)
	}
}

// SPEC 6.12, 17.17: a kept selection is the user's own; an unknown or
// another user's token ticks nothing and confirms nothing.
func TestKeptSelectionIsTheUsersOwn(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id := hn.seedSnapshotWorld()
	snap, err := hn.worlds.TakeSnapshot(id, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	rec := hn.post(PathSnapshotsReview, url.Values{"snap": {ref(id, snap.Name)}}, withCookie(c))
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, PathSnapshotsReview+"?sel=") {
		t.Fatalf("got %d to %q", rec.Code, loc)
	}
	hn.addUser("bob", testPassword)
	other := sessionCookie(hn.post(PathSignIn, signInForm("bob", testPassword)))
	hn.wantRedirect(hn.get(loc, withCookie(other)), PathSnapshots)
	hn.wantRedirect(hn.get(PathSnapshotsReview+"?sel=nope", withCookie(c)), PathSnapshots)
	if got := ticked(hn.get(PathSnapshots+"?sel="+strings.TrimPrefix(loc, PathSnapshotsReview+"?sel="), withCookie(other)).Body.String()); len(got) != 0 {
		t.Errorf("another user's selection ticks %v", got)
	}
	// The selection expires.
	hn.clock.Advance(selectionTTL)
	hn.wantRedirect(hn.get(loc, withCookie(c)), PathSnapshots)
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

// The confirmation's limit is as exact as a snapshot's time: one taken a
// nanosecond after the newest it counted is not taken in.
func TestSelectionRuleStopsAtTheCountedSnapshot(t *testing.T) {
	at := time.Date(2026, 12, 5, 10, 0, 0, 123456789, time.UTC)
	form := url.Values{"rule": {"automatic:base"}, "before": {fmt.Sprint(at.UnixNano())}}
	r, _ := http.NewRequest(http.MethodPost, PathSnapshotsDelete, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	sel := readSelection(r)
	auto := func(t time.Time) world.Snapshot {
		return world.Snapshot{Manifest: world.Manifest{Reason: world.ReasonSwitch, TakenAt: t}}
	}
	if !sel.covers("base", auto(at)) {
		t.Error("the newest counted snapshot is not covered")
	}
	if sel.covers("base", auto(at.Add(time.Nanosecond))) {
		t.Error("a later snapshot is covered")
	}
	if sel.covers("other", auto(at)) {
		t.Error("another world's snapshot is covered")
	}
	if sel.covers("base", world.Snapshot{Manifest: world.Manifest{Reason: world.ReasonManual, TakenAt: at}}) {
		t.Error("a manual snapshot is covered")
	}
}
