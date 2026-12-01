package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

func (r *worldsRig) archived(id string) bool {
	r.t.Helper()
	sum, err := r.worlds.Get(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return sum.Archived
}

// SPEC 5.9, 12.9: archiving from the world page hides the world in a closed
// foldout, says so on its page, offers Unarchive, and is audited; unarchiving
// puts it back in the main list.
func TestArchiveAndUnarchiveFromThePages(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()

	page := r.get(worldPath(id), withCookie(r.cookie)).Body.String()
	if !strings.Contains(page, `id="act-archive"`) || strings.Contains(page, `id="act-unarchive"`) {
		t.Errorf("world page before:\n%s", page)
	}

	rec := r.post(worldPath(id)+"/archive", url.Values{}, withCookie(r.cookie))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != worldPath(id)+"?archived=on" {
		t.Fatalf("archive: %d %q\n%s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if !r.archived(id) {
		t.Fatal("the world is not archived")
	}
	page = r.get(rec.Header().Get("Location"), withCookie(r.cookie)).Body.String()
	for _, want := range []string{"Second is archived.", `id="act-unarchive"`, "Archived world", `<span class="badge">Archived</span>`} {
		if !strings.Contains(page, want) {
			t.Errorf("archived world page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `id="act-archive"`) || strings.Contains(page, `id="act-switch"`) {
		t.Errorf("an archived world still offers Archive or Switch:\n%s", page)
	}

	// The list keeps it out of the main list and shows it in a closed foldout.
	list := r.get(PathWorlds, withCookie(r.cookie)).Body.String()
	if !strings.Contains(list, `<summary>Archived worlds (1)</summary>`) || strings.Contains(list, `<details class="disclosure" id="archived-worlds" open`) {
		t.Errorf("worlds list:\n%s", list)
	}
	mainList, foldout, _ := strings.Cut(list, `id="archived-worlds"`)
	if strings.Contains(mainList, `href="`+worldPath(id)+`"`) || !strings.Contains(foldout, `href="`+worldPath(id)+`"`) {
		t.Errorf("the archived world is not only in the foldout:\n%s", list)
	}

	if got := r.auditOf(AuditWorldArchive); len(got) != 1 || got[0].WorldID != id || got[0].Username != "alice" || got[0].TokenName != "" {
		t.Errorf("audit: %+v", got)
	}

	rec = r.post(worldPath(id)+"/unarchive", url.Values{}, withCookie(r.cookie))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != worldPath(id)+"?archived=off" {
		t.Fatalf("unarchive: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if r.archived(id) {
		t.Fatal("the world is still archived")
	}
	if got := r.auditOf(AuditWorldUnarchive); len(got) != 1 || got[0].WorldID != id {
		t.Errorf("audit: %+v", got)
	}
	list = r.get(PathWorlds, withCookie(r.cookie)).Body.String()
	if strings.Contains(list, "archived-worlds") {
		t.Errorf("an empty archive still shows a foldout:\n%s", list)
	}
}

// A second submit, or an MCP retry, changes nothing and records nothing.
func TestArchiveAgainIsNotAuditedAgain(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()
	for range 2 {
		if rec := r.post(worldPath(id)+"/archive", url.Values{}, withCookie(r.cookie)); rec.Code != http.StatusSeeOther {
			t.Fatalf("archive: %d", rec.Code)
		}
	}
	if res, _ := call(t, r.cs, "archive_world", map[string]any{"world_id": id}); res.IsError {
		t.Fatalf("archive again: %s", resultText(res))
	}
	if got := r.auditOf(AuditWorldArchive); len(got) != 1 {
		t.Errorf("%d archive entries, want 1: %+v", len(got), got)
	}
}

// SPEC 5.9: when every world is archived the main panel still says so and
// keeps the way to add a world; the worlds stay in the foldout, each under a
// heading of its own.
func TestWorldsPageWhenEveryWorldIsArchived(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()
	if _, err := r.worlds.SetArchived(context.Background(), id, true); err != nil {
		t.Fatal(err)
	}
	// The active world goes by hand: archive refuses it.
	r.archiveByHand(r.activeID())
	list := r.get(PathWorlds, withCookie(r.cookie)).Body.String()
	for _, want := range []string{"All your worlds are archived.", `id="act-upload-save"`, `<summary>Archived worlds (2)</summary>`, `<h2 id="world-` + id + `">`} {
		if !strings.Contains(list, want) {
			t.Errorf("worlds list lacks %q:\n%s", want, list)
		}
	}
	if strings.Contains(list, "<h3") {
		t.Errorf("an archived world's name is not under an h2:\n%s", list)
	}
}

// SPEC 5.9: the crash box and the switch notice never offer a switch back to
// an archived world, which would be refused.
func TestNoSwitchBackToAnArchivedWorld(t *testing.T) {
	notice := &game.SwitchNotice{SwitchInfo: game.SwitchInfo{From: "a", To: "b", Presented: true}}
	p := ServerPage{WorldNames: map[string]string{"a": "Alpha"}, Status: game.Status{Notice: notice}}
	if o := p.SwitchBack(); o == nil || o.Name != "Alpha" {
		t.Fatalf("switch back = %+v, want an offer for Alpha", o)
	}
	p.ArchivedWorlds = map[string]bool{"a": true}
	if o := p.SwitchBack(); o != nil {
		t.Errorf("switch back to an archived world = %+v", o)
	}

	done := ServerPage{HaveResult: true, Result: actionResult{Action: game.AuditSwitch, From: "a"}, WorldNames: map[string]string{"a": "Alpha"}}
	if o := done.switchBackOffer(); o == nil {
		t.Fatal("no offer after a switch that worked")
	}
	done.ArchivedWorlds = map[string]bool{"a": true}
	if o := done.switchBackOffer(); o != nil {
		t.Errorf("offer after a switch, from an archived world: %+v", o)
	}
}

// SPEC 5.9: the active world cannot be archived: the page says why, even to
// a hand-made request, and nothing is audited.
func TestArchiveRefusesTheActiveWorld(t *testing.T) {
	r := newWorldsRig(t)
	active, _ := r.seedTwo()

	page := r.get(worldPath(active), withCookie(r.cookie)).Body.String()
	if strings.Contains(page, `id="act-archive"`) || !strings.Contains(page, "the active world cannot be archived") {
		t.Errorf("active world page:\n%s", page)
	}
	rec := r.post(worldPath(active)+"/archive", url.Values{}, withCookie(r.cookie))
	if rec.Code != http.StatusConflict {
		t.Errorf("forced archive: %d\n%s", rec.Code, rec.Body)
	}
	wantToast(t, "forced archive", rec.Body.String(), true, "This is the active world, and the active world cannot be archived. Switch to another world first.")
	if r.archived(active) || len(r.auditOf(AuditWorldArchive)) != 0 {
		t.Error("the active world was archived or audited")
	}
}

// A crafted link cannot put the done message on a world in the other state.
func TestArchiveDoneMessageNeedsTheState(t *testing.T) {
	sum := world.Summary{Name: "Second", Archived: true}
	if archiveDone(archiveOn, sum).IsZero() || !archiveDone(archiveOff, sum).IsZero() || !archiveDone("", sum).IsZero() {
		t.Error("an archived world shows the wrong message")
	}
	sum.Archived = false
	if !archiveDone(archiveOn, sum).IsZero() || archiveDone(archiveOff, sum).IsZero() {
		t.Error("an unarchived world shows the wrong message")
	}
}

// SPEC 5.9: a refusal to start or switch an archived world has its own
// words, on every page that shows start errors.
func TestArchivedStartErrorHasWords(t *testing.T) {
	status, msg := gameError(&game.StartError{Kind: game.StartArchived})
	if status != http.StatusConflict || !strings.Contains(inEnglish(msg), "archived") {
		t.Errorf("gameError = %d %q", status, inEnglish(msg))
	}
}

// SPEC 5.9, 21.7: archive_world and unarchive_world do what the page does, in
// one call each, audited with the token's name; list_worlds says which worlds
// are archived.
func TestMCPArchiveAndUnarchive(t *testing.T) {
	r := newWorldsRig(t)
	active, id := r.seedTwo()

	res, out := call(t, r.cs, "archive_world", map[string]any{"world_id": id})
	if res.IsError || out["archived"] != true {
		t.Fatalf("archive: %s %s", resultText(res), asJSON(out))
	}
	if !r.archived(id) {
		t.Fatal("the world is not archived")
	}
	if got := r.auditOf(AuditWorldArchive); len(got) != 1 || got[0].TokenName != "Claude" || got[0].Username != "alice" || got[0].WorldID != id {
		t.Errorf("audit: %+v", got)
	}
	_, list := call(t, r.cs, "list_worlds", nil)
	worlds, _ := list["worlds"].([]any)
	seen := map[string]bool{}
	for _, w := range worlds {
		m, _ := w.(map[string]any)
		seen[m["id"].(string)], _ = m["archived"].(bool)
	}
	if len(seen) != 2 || !seen[id] || seen[active] {
		t.Errorf("list_worlds archived flags: %v", seen)
	}

	// The active world is refused with the page's words, and nothing is audited.
	res, _ = call(t, r.cs, "archive_world", map[string]any{"world_id": active})
	if !res.IsError || !strings.Contains(resultText(res), "active world cannot be archived") {
		t.Errorf("active: %s", resultText(res))
	}
	if r.archived(active) || len(r.auditOf(AuditWorldArchive)) != 1 {
		t.Error("the active world was archived or audited")
	}
	if res, _ = call(t, r.cs, "archive_world", map[string]any{"world_id": "nope"}); !res.IsError {
		t.Error("an unknown world was archived")
	}
	if res, _ = call(t, r.cs, "archive_world", map[string]any{}); !res.IsError {
		t.Error("an archive with no world_id was accepted")
	}

	res, out = call(t, r.cs, "unarchive_world", map[string]any{"world_id": id})
	if res.IsError || out["archived"] != false || r.archived(id) {
		t.Fatalf("unarchive: %s %s", resultText(res), asJSON(out))
	}
	if got := r.auditOf(AuditWorldUnarchive); len(got) != 1 || got[0].TokenName != "Claude" || got[0].WorldID != id {
		t.Errorf("audit: %+v", got)
	}
}

// activeID is the active world's id.
func (r *worldsRig) activeID() string {
	r.t.Helper()
	id, _, err := r.store.ActiveWorld(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

// archiveByHand sets the flag in world.json, which SetArchived refuses for the
// active world.
func (r *worldsRig) archiveByHand(id string) {
	r.t.Helper()
	p := filepath.Join(r.worlds.Dirs().Worlds, id, world.MetaFile)
	b, err := os.ReadFile(p) //nolint:gosec // a test temp file
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "{", `{"archived": true,`, 1)), 0o600); err != nil { //nolint:gosec // a test temp file
		r.t.Fatal(err)
	}
}

// SPEC 5.9: an archived world's row in the foldout offers its two next
// steps, Saves and Unarchive, each named by the world it acts on, and
// Unarchive there brings the world back.
func TestArchivedRowOffersSavesAndUnarchive(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()
	if rec := r.post(worldPath(id)+"/archive", url.Values{}, withCookie(r.cookie)); rec.Code != http.StatusSeeOther {
		t.Fatalf("archive: %d", rec.Code)
	}
	list := r.get(PathWorlds, withCookie(r.cookie)).Body.String()
	mainList, foldout, _ := strings.Cut(list, `id="archived-worlds"`)
	for _, want := range []string{
		`<a href="` + savesPath(id) + `" class="button" aria-describedby="world-` + id + `">Saves</a>`,
		`<form method="post" action="` + unarchivePath(id) + `?return=%2Fworlds" hx-post="` + unarchivePath(id) + `?return=%2Fworlds" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place><button type="submit" class="button" id="act-unarchive-` + id + `" aria-describedby="world-` + id + `">`,
	} {
		if !strings.Contains(foldout, want) {
			t.Errorf("archived row lacks %q:\n%s", want, foldout)
		}
	}
	if strings.Contains(mainList, `id="act-unarchive-`) {
		t.Error("the main list offers Unarchive")
	}
	// It comes back to the list, whose toast links to the world.
	rec := r.post(withReturn(unarchivePath(id), PathWorlds), url.Values{}, withCookie(r.cookie))
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || r.archived(id) || loc != PathWorlds+"?unarchived="+id {
		t.Fatalf("unarchive from the row: %d to %q, archived %v", rec.Code, loc, r.archived(id))
	}
	region := toastRegion(r.get(PathWorlds+"?unarchived="+id, withCookie(r.cookie)).Body.String())
	wantIn(t, "worlds list", region, `is unarchived. <a href="`+worldPath(id)+`">Open `)
	// A forged return lands on the world's page, as before.
	r.post(worldPath(id)+"/archive", url.Values{}, withCookie(r.cookie))
	rec = r.post(withReturn(unarchivePath(id), "//evil.example"), url.Values{}, withCookie(r.cookie))
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, worldPath(id)+"?archived=") {
		t.Errorf("forged return: to %q", loc)
	}
}

// SPEC 7.6: a start that a stop ended says so, in every language, rather
// than that the game did not start.
func TestStartEndedByStopHasItsOwnWords(t *testing.T) {
	status, msg := gameError(&game.StartError{Kind: game.StartStopAsked})
	if status != http.StatusConflict || msg.Key != "server.start.stop_asked" || !strings.Contains(inEnglish(msg), "stop was asked") {
		t.Errorf("gameError = %d %s %q", status, msg.Key, inEnglish(msg))
	}
	for _, l := range i18n.Languages {
		if got := l.Tag.Format(msg); got == "" || got == msg.Key {
			t.Errorf("%s: %q", l.Tag, got)
		}
	}
}
