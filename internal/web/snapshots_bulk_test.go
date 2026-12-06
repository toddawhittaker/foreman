package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

func ref(id, name string) string { return id + "/" + name }

// playOn replaces the world's save, so snapshots taken before it hold the
// old save alone (or share it only with each other).
func (hn *harness) playOn(id string) {
	hn.t.Helper()
	p := filepath.Join(hn.worlds.Dirs().Worlds, id, "saves", "base.zip")
	if err := os.Remove(p); err != nil {
		hn.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("the world moved on"), 0o600); err != nil {
		hn.t.Fatal(err)
	}
}

// follow posts a form, wants a redirect to a short address, so a reload
// never asks to post again (SPEC 6.12, 17.17), and gets that page.
func (hn *harness) follow(path string, form url.Values, c *http.Cookie) *httptest.ResponseRecorder {
	hn.t.Helper()
	rec := hn.post(path, form, withCookie(c))
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || loc == "" {
		hn.t.Fatalf("POST %s: %d, want a redirect\n%s", path, rec.Code, rec.Body.String())
	}
	if len(loc) > maxAddress {
		hn.t.Fatalf("POST %s: the address is %d bytes", path, len(loc))
	}
	return hn.get(loc, withCookie(c))
}

// ticked lists the checkbox values that start ticked on a page.
func ticked(body string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`<input type="checkbox" name="snap" value="([^"]+)"( checked)?[^>]*>`).FindAllStringSubmatch(body, -1) {
		if m[2] != "" {
			out = append(out, m[1])
		}
	}
	return out
}

// SPEC 6.12: the shortcut ticks automatic snapshots only, in one world or
// all of them, and keeps what was ticked by hand; it deletes nothing.
func TestSelectAllAutomaticTicksOnlyAutomaticSnapshots(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, other := hn.seedTwo()
	manual, err := hn.worlds.TakeSnapshot(id, "Mine", "alice")
	if err != nil {
		t.Fatal(err)
	}
	hn.clock.Advance(time.Minute)
	auto, err := hn.worlds.AutoSnapshot(id, world.ReasonSwitch, world.LabelBeforeSwitch, "alice")
	if err != nil {
		t.Fatal(err)
	}
	hn.clock.Advance(time.Minute)
	otherAuto, err := hn.worlds.AutoSnapshot(other, world.ReasonSwitch, world.LabelBeforeSwitch, "alice")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) []string {
		rec := hn.get(path, withCookie(c))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", path, rec.Code)
		}
		return ticked(rec.Body.String())
	}
	// The shortcut posts its selection, so no address carries it, and
	// redirects to the list it came from.
	press := func(path string, form url.Values) []string {
		rec := hn.follow(path+"/select", form, c)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s/select, then GET: %d", path, rec.Code)
		}
		return ticked(rec.Body.String())
	}
	if got := get(PathSnapshots); len(got) != 0 {
		t.Errorf("a fresh page ticks %v", got)
	}
	if got := press(PathSnapshots, url.Values{"select": {"automatic"}}); len(got) != 2 || got[0] != ref(id, auto.Name) || got[1] != ref(other, otherAuto.Name) {
		t.Errorf("all worlds ticked %v", got)
	}
	if got := press(PathSnapshots, url.Values{"select": {"automatic:" + other}}); len(got) != 1 || got[0] != ref(other, otherAuto.Name) {
		t.Errorf("one world ticked %v", got)
	}
	// A box ticked by hand stays ticked when the shortcut is pressed.
	if got := press(PathSnapshots, url.Values{"select": {"automatic"}, "snap": {ref(id, manual.Name)}}); len(got) != 3 {
		t.Errorf("hand tick lost: %v", got)
	}
	if got := press(snapshotsPath(id), url.Values{"select": {"automatic"}}); len(got) != 1 || got[0] != ref(id, auto.Name) {
		t.Errorf("the world's page ticked %v", got)
	}
	// A value that names no snapshot is ignored.
	if got := press(PathSnapshots, url.Values{"snap": {"../etc", "nope", ref("..", manual.Name)}}); len(got) != 0 {
		t.Errorf("bad values ticked %v", got)
	}
	if list, _ := hn.worlds.Snapshots(id); len(list) != 2 {
		t.Errorf("a shortcut deleted something: %+v", list)
	}
	if len(hn.audits(AuditSnapshotDelete)) != 0 {
		t.Error("a shortcut was audited as a delete")
	}
}

// SPEC 6.12: the confirmation states what the whole selection frees, which
// is more than the sum of its rows when they share a file only with each
// other, and says when rollback goes with a snapshot.
func TestBulkDeleteConfirmationCountsTheSelectionTogether(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, first, second := hn.seedTwoSnapshots()
	hn.playOn(id)
	count, err := hn.worlds.CountSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	both := []world.SnapshotRef{{WorldID: id, Name: first.Name}, {WorldID: id, Name: second.Name}}
	alone := count.Frees(both[:1]) + count.Frees(both[1:])
	together := count.Frees(both)
	if together <= alone {
		t.Fatalf("the test needs a shared file: alone %d, together %d", alone, together)
	}

	form := url.Values{"snap": {ref(id, first.Name), ref(id, second.Name), ref(id, "20991103T142500Z"), "junk"}}
	rec := hn.post(PathSnapshotsReview, form, withCookie(c))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	for _, want := range []string{
		`<h1>Delete 2 snapshots?</h1>`, `Base: &#34;First&#34;, taken`, `Base: &#34;Second&#34;, taken`,
		"Free " + world.FormatBytes(together) + " of disk space",
		"Already deleted", "is deleted already",
		`<input type="hidden" name="snap" value="` + ref(id, first.Name) + `">`,
		`<input type="hidden" name="snap" value="` + ref(id, second.Name) + `">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("confirmation missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `value="`+ref(id, "20991103T142500Z")+`"`) {
		t.Error("a snapshot that is gone would be posted")
	}
	if len(hn.audits(AuditSnapshotDelete)) != 0 {
		t.Error("the confirmation page wrote an audit entry")
	}

	rec = hn.post(PathSnapshotsReview, nil, withCookie(c))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Nothing is ticked.") {
		t.Errorf("nothing ticked: %d", rec.Code)
	}
	hn.wantRedirect(hn.post(PathSnapshotsReview, form), PathSignIn)
	if rec := hn.post(PathSnapshotsReview, form, withCookie(c), withHeader("Sec-Fetch-Site", "cross-site")); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", rec.Code)
	}
}

// A gone snapshot whose name has the right shape but no real date is listed
// by its name, never with the zero date.
func TestBulkDeleteGoneSnapshotWithoutADateShowsItsName(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id := hn.seedSnapshotWorld()
	const bad = "99999999T999999Z"
	if _, ok := world.SnapshotNameTime(bad); ok || !world.ValidSnapshotName(bad) {
		t.Fatal("the test needs a name of the right shape that holds no date")
	}
	rec := hn.post(PathSnapshotsReview, url.Values{"snap": {ref(id, bad)}}, withCookie(c))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Already deleted") {
		t.Fatalf("status %d:\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "the snapshot <code>"+bad+"</code> is deleted already") {
		t.Errorf("the name is not shown:\n%s", body)
	}
	if strings.Contains(body, "0001-01-01") {
		t.Errorf("the zero date is shown:\n%s", body)
	}
}

func TestBulkDeleteWarnsAboutRollback(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id := hn.seedSnapshotWorld()
	// The update holds the world's lock from its snapshot to its write
	// (SPEC 6.2), as the game's update does.
	unlock, err := hn.worlds.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := hn.worlds.AutoSnapshot(id, world.ReasonGameUpdate, world.LabelBeforeUpdate, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := hn.worlds.SetGameVersionHeld(id, snap, "2.0.73"); err != nil {
		t.Fatal(err)
	}
	unlock()
	body := hn.post(PathSnapshotsReview, url.Values{"snap": {ref(id, snap.Name)}}, withCookie(c)).Body.String()
	if !strings.Contains(body, "you can no longer roll Base back to game version 2.0.72") {
		t.Errorf("no rollback warning:\n%s", body)
	}
}

// SPEC 6.12: each snapshot is audited before it goes; only the confirmed
// ones are deleted; the delete returns to the page it started on.
func TestBulkDeleteDeletesAuditsAndReturns(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, first, second := hn.seedTwoSnapshots()
	hn.clock.Advance(time.Minute)
	keep, err := hn.worlds.TakeSnapshot(id, "Keep", "alice")
	if err != nil {
		t.Fatal(err)
	}
	save := filepath.Join(hn.worlds.Dirs().Worlds, id, "saves", "base.zip")

	form := url.Values{"snap": {ref(id, first.Name), ref(id, second.Name)}}
	rec := hn.post(PathSnapshotsDelete, form, withCookie(c))
	hn.wantRedirect(rec, PathSnapshots+"?removed=2")
	if list, _ := hn.worlds.Snapshots(id); len(list) != 1 || list[0].Name != keep.Name {
		t.Errorf("left %+v", list)
	}
	if b, err := os.ReadFile(save); err != nil || string(b) != "save one" { //nolint:gosec // a test temp file
		t.Errorf("world save after delete: %q %v", b, err)
	}
	got := hn.audits(AuditSnapshotDelete)
	if len(got) != 2 || !strings.Contains(strings.Join(got, "\n"), "alice "+id+" "+first.Name) || !strings.Contains(strings.Join(got, "\n"), "alice "+id+" "+second.Name) {
		t.Errorf("audit %q", got)
	}
	if done := hn.get(rec.Header().Get("Location"), withCookie(c)).Body.String(); !strings.Contains(done, "Foreman deleted 2 snapshots.") {
		t.Error("no done message")
	}

	// From a world's page, the delete returns there.
	rec = hn.post(PathSnapshotsDelete, url.Values{"snap": {ref(id, keep.Name)}, "world": {id}}, withCookie(c))
	hn.wantRedirect(rec, snapshotsPath(id)+"?removed=1")
}

// SPEC 6.12: a delete that fails is reported, and the ones already done
// stay done; a world an operation holds is refused.
func TestBulkDeleteReportsWhatStayed(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, other := hn.seedTwo()
	a, err := hn.worlds.TakeSnapshot(id, "One", "alice")
	if err != nil {
		t.Fatal(err)
	}
	b, err := hn.worlds.TakeSnapshot(other, "Two", "alice")
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := hn.worlds.Lock(other)
	if err != nil {
		t.Fatal(err)
	}
	rec := hn.post(PathSnapshotsDelete, url.Values{"snap": {ref(id, a.Name), ref(other, b.Name)}}, withCookie(c))
	unlock()
	body := rec.Body.String()
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d", rec.Code)
	}
	for _, want := range []string{
		"Foreman deleted the snapshot taken", "1 of 2 snapshots were not deleted.",
		"The last try failed: Another operation is running on this world.", `<h1>Delete 1 snapshot?</h1>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q:\n%s", want, body)
		}
	}
	if list, _ := hn.worlds.Snapshots(id); len(list) != 0 {
		t.Errorf("the free world's snapshot stayed: %+v", list)
	}
	if list, _ := hn.worlds.Snapshots(other); len(list) != 1 {
		t.Errorf("the busy world's snapshot went: %+v", list)
	}
	if got := hn.audits(AuditSnapshotDelete); len(got) != 1 || !strings.Contains(got[0], id) {
		t.Errorf("audit %q", got)
	}

	// Everything busy: nothing goes, nothing is audited, and the page says so.
	unlock, err = hn.worlds.Lock(other)
	if err != nil {
		t.Fatal(err)
	}
	rec = hn.post(PathSnapshotsDelete, url.Values{"snap": {ref(other, b.Name)}}, withCookie(c))
	unlock()
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Nothing was deleted.") {
		t.Errorf("all busy: %d", rec.Code)
	}
	if len(hn.audits(AuditSnapshotDelete)) != 1 {
		t.Error("a refused delete was audited")
	}
}

// A form submitted twice, or with some snapshots already gone, counts what
// is gone as deleted and counts as kept only what really stayed.
func TestBulkDeleteCountsGoneSnapshotsAsDeleted(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, other := hn.seedTwo()
	a, err := hn.worlds.TakeSnapshot(id, "One", "alice")
	if err != nil {
		t.Fatal(err)
	}
	b, err := hn.worlds.TakeSnapshot(other, "Two", "alice")
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"snap": {ref(id, a.Name), ref(other, b.Name)}}
	hn.wantRedirect(hn.post(PathSnapshotsDelete, form, withCookie(c)), PathSnapshots+"?removed=2")
	if n := len(hn.audits(AuditSnapshotDelete)); n != 2 {
		t.Fatalf("%d audit entries after the first post", n)
	}
	// The same form again.
	hn.wantRedirect(hn.post(PathSnapshotsDelete, form, withCookie(c)), PathSnapshots+"?removed=2")
	if n := len(hn.audits(AuditSnapshotDelete)); n != 2 {
		t.Errorf("a resubmit was audited: %d entries", n)
	}

	// One gone, one kept by a running operation: the count says 1 of 2.
	c2, err := hn.worlds.TakeSnapshot(other, "Three", "alice")
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := hn.worlds.Lock(other)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	rec := hn.post(PathSnapshotsDelete, url.Values{"snap": {ref(id, a.Name), ref(other, c2.Name)}}, withCookie(c))
	body := rec.Body.String()
	if rec.Code != http.StatusConflict || !strings.Contains(body, "1 of 2 snapshots were not deleted.") {
		t.Errorf("partial: %d\n%s", rec.Code, body)
	}
	if !strings.Contains(body, "Foreman deleted the snapshot taken") {
		t.Errorf("the gone snapshot is not counted as deleted:\n%s", body)
	}
	if strings.Contains(body, "not there any more") {
		t.Error("a gone snapshot is listed as staying")
	}
}

func TestBulkDeleteRefusesBadRequests(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, first, _ := hn.seedTwoSnapshots()
	form := url.Values{"snap": {ref(id, first.Name)}}

	if rec := hn.post(PathSnapshotsDelete, form, withCookie(c), withHeader("Sec-Fetch-Site", "cross-site")); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", rec.Code)
	}
	// The selection is never read from an address, so a GET deletes nothing.
	if rec := hn.get(PathSnapshotsDelete+"?"+form.Encode(), withCookie(c)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
	if list, _ := hn.worlds.Snapshots(id); len(list) != 2 {
		t.Errorf("a GET removed a snapshot: %+v", list)
	}
	hn.wantRedirect(hn.post(PathSnapshotsDelete, form), PathSignIn)
	for name, bad := range map[string]url.Values{
		"nothing ticked": {},
		"bad values":     {"snap": {"../" + first.Name, id + "/../" + first.Name, id + "/x", ref("..", first.Name), "", "/"}},
	} {
		if rec := hn.post(PathSnapshotsDelete, bad, withCookie(c)); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	// A snapshot that is not there counts as deleted: the Done page, with
	// nothing removed and nothing audited.
	rec := hn.post(PathSnapshotsDelete, url.Values{"snap": {ref(id, "20991103T142500Z")}}, withCookie(c))
	hn.wantRedirect(rec, PathSnapshots+"?removed=1")
	if list, _ := hn.worlds.Snapshots(id); len(list) != 2 {
		t.Errorf("a refused delete removed a snapshot: %+v", list)
	}
	if len(hn.audits(AuditSnapshotDelete)) != 0 {
		t.Error("a refused delete was audited")
	}
}

// addresses lists every link and form address a page carries.
func addresses(body string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?:href|action|formaction)="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

// wantShortAddresses checks every address against maxAddress (SPEC 17).
func (hn *harness) wantShortAddresses(page string, body string) {
	hn.t.Helper()
	if len(addresses(body)) == 0 {
		hn.t.Fatalf("%s: found no addresses to check", page)
	}
	for _, a := range addresses(body) {
		if len(a) > maxAddress {
			hn.t.Errorf("%s: an address is %d bytes: %.80s...", page, len(a), a)
		}
	}
}

// SPEC 6.12: 200 ticked snapshots add nothing to any address. The selection
// is posted, the delete says how many went, and each is still audited.
func TestBulkDeleteOf200SnapshotsKeepsEveryAddressShort(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id := hn.seedSnapshotWorld()
	const n = 200
	var picks []string
	for range n {
		hn.clock.Advance(time.Second)
		sn, err := hn.worlds.TakeSnapshot(id, "Bulk", "alice")
		if err != nil {
			t.Fatal(err)
		}
		picks = append(picks, ref(id, sn.Name))
	}
	form := url.Values{"snap": picks, "world": {id}}

	for _, path := range []string{PathSnapshots + "/select", snapshotsPath(id) + "/select", PathSnapshotsReview} {
		var body string
		if path == PathSnapshotsReview {
			body = hn.post(path, form, withCookie(c)).Body.String()
		} else {
			body = hn.follow(path, form, c).Body.String()
		}
		hn.wantShortAddresses(path, body)
		if path != PathSnapshotsReview && len(ticked(body)) == 0 {
			t.Errorf("%s ticked nothing", path)
		}
	}
	review := hn.post(PathSnapshotsReview, form, withCookie(c)).Body.String()
	if got := strings.Count(review, `<input type="hidden" name="snap"`); got != n {
		t.Fatalf("the confirmation posts %d snapshots, want %d", got, n)
	}

	rec := hn.post(PathSnapshotsDelete, form, withCookie(c))
	loc := rec.Header().Get("Location")
	if len(loc) > maxAddress || loc != snapshotsPath(id)+"?removed=200" {
		t.Fatalf("the result address is %d bytes: %.80s", len(loc), loc)
	}
	done := hn.get(loc, withCookie(c)).Body.String()
	hn.wantShortAddresses("result", done)
	if !strings.Contains(done, "Foreman deleted 200 snapshots.") {
		t.Errorf("the result does not say how many were deleted:\n%s", done)
	}
	if got := len(hn.audits(AuditSnapshotDelete)); got != n {
		t.Errorf("%d audit entries, want one for each of %d", got, n)
	}
	if list, _ := hn.worlds.Snapshots(id); len(list) != 0 {
		t.Errorf("%d snapshots left", len(list))
	}
}

// SPEC 6.12: a count in the address is read as a count and nothing else.
func TestRemovedCountIgnoresJunk(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.seedSnapshotWorld()
	if body := hn.get(PathSnapshots+"?removed=1", withCookie(c)).Body.String(); !strings.Contains(body, "Foreman deleted 1 snapshot.") {
		t.Errorf("a count of one:\n%s", body)
	}
	for _, v := range []string{"abc", "-3", "0", ""} {
		if body := hn.get(PathSnapshots+"?removed="+v, withCookie(c)).Body.String(); strings.Contains(body, "Foreman deleted") {
			t.Errorf("removed=%q shows a result", v)
		}
	}
}

// DESIGN 6, "Toasts": Select all automatic with no automatic snapshot says
// so in a toast, which takes no room and no focus, so nothing on the page
// moves; on both lists.
func TestSelectAllAutomaticWithNoneSaysSoInAToast(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	id, _ := hn.seedTwo()
	if _, err := hn.worlds.TakeSnapshot(id, "Mine", "alice"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{PathSnapshots, snapshotsPath(id)} {
		rec := hn.follow(path+"/select", url.Values{"select": {"automatic"}}, c)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s/select: %d", path, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, `id="tick-note"`) {
			t.Errorf("%s: the note is drawn in the page", path)
		}
		region := body[strings.Index(body, `id="toasts"`):]
		if !strings.Contains(region, "There are no automatic snapshots to tick.") {
			t.Errorf("%s: no toast says there was nothing to tick", path)
		}
	}
}
