package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Restoring or deleting for good several deleted worlds at once (SPEC 5.10).
// The ticked worlds travel in a posted form, never in an address. Each
// review path answers with the page that confirms the ticked worlds; the
// action path does what that page listed.
const (
	PathDeletedRestoreReview = PathDeleted + "/restore/review"
	PathDeletedRestore       = PathDeleted + "/restore"
	PathDeletedForgetReview  = PathDeleted + "/delete/review"
	PathDeletedForget        = PathDeleted + "/delete"

	// fieldTicked carries one ticked world: its id on Deleted worlds and on
	// the Delete for good confirmation, and "<id>/<snapshot>" on the
	// Restore confirmation, which names the snapshot it listed.
	fieldTicked = "world"
	// fieldConfirmCount is the number of worlds typed to confirm a delete
	// for good.
	fieldConfirmCount = "confirm_count"
	// fieldConfirmName is the one world's typed name, as on the single page.
	fieldConfirmName = "confirm_name"
	// restoredManyQuery carries each world a bulk restore brought back, as
	// "<id>/<snapshot>", to the Deleted worlds page.
	restoredManyQuery = "restored"
	// goneManyQuery carries each world a bulk delete removed for good.
	goneManyQuery = "gone"
	// maxNamedRestores is how many restored worlds get a toast each; past
	// it one toast counts them and links the world list.
	maxNamedRestores = 3
)

func (s *server) deletedBulkRoutes() {
	s.mux.HandleFunc("POST "+PathDeletedRestoreReview, s.requireUser(s.handleDeletedRestoreReview))
	s.mux.HandleFunc("POST "+PathDeletedRestore, s.requireUser(s.handleDeletedRestore))
	s.mux.HandleFunc("POST "+PathDeletedForgetReview, s.requireUser(s.handleDeletedForgetReview))
	s.mux.HandleFunc("POST "+PathDeletedForget, s.requireUser(s.handleDeletedForget))
}

// DeletedBulkItem is one ticked world on a bulk confirmation page.
type DeletedBulkItem struct {
	World world.DeletedWorld
	// Snapshot is what a restore brings it back from: its newest snapshot,
	// normally "Before delete".
	Snapshot world.Snapshot
	// Bytes is the size of its snapshots, for a delete for good.
	Bytes uint64
}

// DeletedBulkPage confirms restoring, or deleting for good, the ticked
// deleted worlds (SPEC 5.10, DESIGN 7.4).
type DeletedBulkPage struct {
	// ForGood is true for Delete for good; false for Restore.
	ForGood bool
	Items   []DeletedBulkItem
	// Frees is what deleting them for good frees (SPEC 6.6).
	Frees uint64
	// ConfirmCount refills the typed number, and ConfirmName the typed
	// name, after a mistake. One world asks for its name, as the single
	// page does; more ask for how many (Decision 2026-11-28, SPEC 5.10).
	ConfirmCount string
	ConfirmName  string
	ConfirmError i18n.Msg
	// Error says why the page cannot go on, such as nothing ticked.
	Error i18n.Msg
}

func (DeletedBulkPage) templateName() string { return "deletedbulk" }
func (DeletedBulkPage) navItem() string      { return PathWorlds }

func (p DeletedBulkPage) toasts() []Toast { return errorToast(p.Error) }

func (p DeletedBulkPage) hasErrors() bool { return !p.ConfirmError.IsZero() || !p.Error.IsZero() }

// Problems lists the typed field's error for the summary.
func (p DeletedBulkPage) Problems() []Problem {
	return problems(Problem{p.ConfirmID(), p.ConfirmError})
}

// AsksName is true when the page asks for the one world's typed name
// rather than the number of worlds.
func (p DeletedBulkPage) AsksName() bool { return len(p.Items) == 1 }

// ConfirmID is the id of the typed field.
func (p DeletedBulkPage) ConfirmID() string {
	if p.AsksName() {
		return "confirm-name"
	}
	return "confirm-count"
}

// Count is how many worlds the page lists.
func (p DeletedBulkPage) Count() int { return len(p.Items) }

// Path is where the confirmation posts.
func (p DeletedBulkPage) Path() string {
	if p.ForGood {
		return PathDeletedForget
	}
	return PathDeletedRestore
}

// BackPath is where cancelling goes.
func (DeletedBulkPage) BackPath() string { return PathDeleted }

// Value is what a world's hidden field posts: the id, and for a restore
// the snapshot listed for it.
func (p DeletedBulkPage) Value(i DeletedBulkItem) string {
	if p.ForGood {
		return i.World.ID
	}
	return refValue(i.World.ID, i.Snapshot.Name)
}

// Heading names what the page asks.
func (p DeletedBulkPage) Heading() i18n.Msg {
	if p.ForGood {
		return i18n.M("worlds.deleted.bulk.forgood.question", "count", p.Count())
	}
	return i18n.M("worlds.deleted.bulk.restore.question", "count", p.Count())
}

// Button names the confirming button.
func (p DeletedBulkPage) Button() i18n.Msg {
	if p.ForGood {
		return i18n.M("worlds.deleted.forgood.button")
	}
	return i18n.M("worlds.deleted.bulk.restore.button", "count", p.Count())
}

// deletedWorlds reads the deleted worlds by id.
func (s *server) deletedWorlds() (map[string]world.DeletedWorld, error) {
	list, err := s.worlds.Deleted()
	if err != nil {
		return nil, err
	}
	out := make(map[string]world.DeletedWorld, len(list))
	for _, d := range list {
		out[d.ID] = d
	}
	return out, nil
}

// tickedIDs reads the ticked world ids, without repeats, leaving out any
// value that is not an id. Only ids are read from a Deleted worlds form.
func tickedIDs(r *http.Request) []string {
	var ids []string
	for _, v := range r.PostForm[fieldTicked] {
		if world.ValidID(v) && !slices.Contains(ids, v) {
			ids = append(ids, v)
		}
	}
	return ids
}

// tickedRefs reads the worlds and snapshots a Restore confirmation listed,
// without repeats or values that name no snapshot, one per world.
func tickedRefs(r *http.Request) []world.SnapshotRef {
	var refs []world.SnapshotRef
	for _, v := range r.PostForm[fieldTicked] {
		ref, ok := parseRef(v)
		if ok && !slices.ContainsFunc(refs, func(o world.SnapshotRef) bool { return o.WorldID == ref.WorldID }) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// bulkItems is the confirmation's list for ids: only deleted worlds, so a
// live or archived world's id, or one already gone, is left out.
func (s *server) bulkItems(ids []string, forGood bool) ([]DeletedBulkItem, uint64, error) {
	deleted, err := s.deletedWorlds()
	if err != nil {
		return nil, 0, err
	}
	var items []DeletedBulkItem
	var frees uint64
	for _, id := range ids {
		d, ok := deleted[id]
		if !ok {
			continue
		}
		item := DeletedBulkItem{World: d, Snapshot: d.Snapshots[0]}
		if forGood {
			count, err := s.worlds.CountWorldSnapshots(id)
			if err != nil {
				return nil, 0, err
			}
			for _, sn := range count.Snapshots() {
				item.Bytes += sn.DiskSize()
			}
			frees += count.Total()
		}
		items = append(items, item)
	}
	return items, frees, nil
}

// bulkReview answers a review post with the confirmation for the ticked
// worlds; it changes nothing.
func (s *server) bulkReview(w http.ResponseWriter, r *http.Request, u store.User, forGood bool) {
	if !s.readForm(w, r) {
		return
	}
	items, frees, err := s.bulkItems(tickedIDs(r), forGood)
	if err != nil {
		s.fail(w, r, "read deleted worlds", err)
		return
	}
	p := DeletedBulkPage{ForGood: forGood, Items: items, Frees: frees}
	status := http.StatusOK
	if len(items) == 0 {
		p.Error, status = i18n.M("worlds.deleted.bulk.nothing_ticked"), http.StatusBadRequest
	}
	s.page(w, r, status, u.Username, p)
}

func (s *server) handleDeletedRestoreReview(w http.ResponseWriter, r *http.Request, u store.User) {
	s.bulkReview(w, r, u, false)
}

func (s *server) handleDeletedForgetReview(w http.ResponseWriter, r *http.Request, u store.User) {
	s.bulkReview(w, r, u, true)
}

// deletedFailure words why one world's restore or delete did not happen,
// logging a fault whose detail the page must not carry. fault is true for
// a fault.
func (s *server) deletedFailure(r *http.Request, id string, err error) (msg i18n.Msg, fault bool) {
	if reason, busy := busyReason(err); busy {
		return reason, false
	}
	status, msg := gameError(err)
	switch status {
	case http.StatusNotFound:
		return i18n.M("worlds.deleted.bulk.not_deleted"), false
	case http.StatusInternalServerError:
		s.log.Error("act on a deleted world", "method", r.Method, "path", r.URL.Path, "world", id, "error", err)
		return i18n.M("worlds.deleted.bulk.fault"), true
	}
	return msg, false
}

// restoreDeleted brings one deleted world back from snapshot snap as the
// single restore does (SPEC 6.5): a deleted world has no game running, so
// it is done before the reply, recorded as restore first. A world that is
// not deleted is refused, so a tampered form cannot restore a live or
// archived one.
func (s *server) restoreDeleted(ctx context.Context, by game.Actor, ref world.SnapshotRef) error {
	deleted, err := s.deletedWorlds()
	if err != nil {
		return err
	}
	if _, ok := deleted[ref.WorldID]; !ok {
		return world.ErrNotDeleted
	}
	if s.game == nil {
		_, err = s.worlds.Restore(ctx, ref.WorldID, ref.Name, by.Username)
		return err
	}
	_, err = s.game.Restore(ctx, ref.WorldID, by, ref.Name, game.StopOptions{Countdown: s.stopCountdown(ctx)})
	return err
}

// handleDeletedRestore restores each world the confirmation listed, one at
// a time. A failure does not stop the others. With none failed it returns
// to Deleted worlds, whose toasts link each world; otherwise Deleted worlds
// is shown at once with a toast for each result.
func (s *server) handleDeletedRestore(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	refs := tickedRefs(r)
	if len(refs) == 0 {
		s.page(w, r, http.StatusBadRequest, u.Username, DeletedBulkPage{Error: i18n.M("worlds.deleted.bulk.nothing_ticked")})
		return
	}
	var done []world.SnapshotRef
	var failed []Toast
	fault := false
	for _, ref := range refs {
		name := s.worlds.SnapshotWorldName(ref.WorldID, ref.Name)
		err := s.restoreDeleted(r.Context(), actor(u), ref)
		if err == nil {
			done = append(done, ref)
			continue
		}
		reason, bad := s.deletedFailure(r, ref.WorldID, err)
		fault = fault || bad
		failed = append(failed, Toast{Error: true, Text: i18n.M("worlds.deleted.bulk.restore_failed", "world", name, "reason", reason)})
	}
	if len(failed) == 0 {
		q := url.Values{}
		for _, ref := range done {
			q.Add(restoredManyQuery, refValue(ref.WorldID, ref.Name))
		}
		http.Redirect(w, r, PathDeleted+"?"+q.Encode(), http.StatusSeeOther)
		return
	}
	s.deletedResults(w, r, u, fault, append(s.restoredToasts(r.Context(), done, nil), failed...))
}

// handleDeletedForget deletes for good each world the confirmation listed,
// once the one world's name, or the number of worlds, is typed. Each is recorded as
// world-delete-for-good before its snapshots go (SPEC 5.10, 12.9). A
// failure does not stop the others.
func (s *server) handleDeletedForget(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	ids := tickedIDs(r)
	items, frees, err := s.bulkItems(ids, true)
	if err != nil {
		s.fail(w, r, "read deleted worlds", err)
		return
	}
	p := DeletedBulkPage{ForGood: true, Items: items, Frees: frees,
		ConfirmCount: strings.TrimSpace(r.PostFormValue(fieldConfirmCount)), ConfirmName: r.PostFormValue(fieldConfirmName)}
	if len(items) == 0 {
		p.Error = i18n.M("worlds.deleted.bulk.nothing_ticked")
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	if msg, ok := p.confirmed(len(ids)); !ok {
		p.ConfirmError = msg
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	gone := 0
	var failed []Toast
	fault := false
	for _, item := range items {
		d := item.World
		err := s.forgetWorld(d.ID, func(held world.DeletedWorld) error {
			return s.addAudit(r.Context(), actor(u), AuditWorldDeleteForGood, held.ID, forgetDetail(held))
		})
		if err == nil {
			gone++
			continue
		}
		reason, bad := s.deletedFailure(r, d.ID, err)
		fault = fault || bad
		failed = append(failed, Toast{Error: true, Text: i18n.M("worlds.deleted.bulk.forgood_failed", "world", d.Name, "reason", reason)})
	}
	if len(failed) == 0 {
		q := url.Values{}
		for _, item := range items {
			q.Add(goneManyQuery, item.World.ID)
		}
		http.Redirect(w, r, PathDeleted+"?"+q.Encode(), http.StatusSeeOther)
		return
	}
	var toasts []Toast
	if gone > 0 {
		toasts = append(toasts, goneToast(gone, nil))
	}
	s.deletedResults(w, r, u, fault, append(toasts, failed...))
}

// confirmed checks what was typed against the worlds the page lists, posted
// being how many ids the form posted: one world's exact name, or for more
// the number of worlds. The number must be every world the form posts, so a
// form with a world added after the page listed them, or with one no longer
// deleted, is refused whole and nothing goes. msg says what to type.
func (p DeletedBulkPage) confirmed(posted int) (msg i18n.Msg, ok bool) {
	if p.AsksName() {
		// The page asks one world's name, even when the form posted more
		// ids than it still lists; that form is refused whole.
		name := p.Items[0].World.Name
		return i18n.M("worlds.delete.wrong_name", "name", name), posted == 1 && p.ConfirmName == name
	}
	n, err := strconv.Atoi(p.ConfirmCount)
	return i18n.M("worlds.deleted.bulk.forgood.wrong_count", "count", len(p.Items)),
		err == nil && n == posted && n == len(p.Items) && n > 1
}

// deletedResults shows Deleted worlds at once with the results of a bulk
// action that did not all work, since why each failed is not carried in
// an address.
func (s *server) deletedResults(w http.ResponseWriter, r *http.Request, u store.User, fault bool, results []Toast) {
	p, err := s.deletedPage(r)
	if err != nil {
		s.fail(w, r, "list deleted worlds", err)
		return
	}
	p.Results = results
	status := http.StatusConflict
	if fault {
		status = http.StatusInternalServerError
	}
	s.page(w, r, status, u.Username, p)
}

// restoredDeletedToast is the toast for a world restored from Deleted worlds: it
// names the snapshot and links the world itself, the useful next page.
func restoredDeletedToast(sum world.Summary, snap world.Snapshot, drop []string) Toast {
	link := i18n.LinkMsg{Href: worldPath(sum.ID), Text: i18n.M("worlds.deleted.restored.link", "world", sum.Name)}
	return Toast{Text: i18n.M("worlds.restore.returned", "world", sum.Name, "label", snapshotLabelArg(snap), "link", link), Drop: drop}
}

// restoredToasts are the toasts for the worlds a bulk restore brought back:
// one each, linking the world, or past maxNamedRestores one that counts
// them and links the world list. Only worlds that are live again with the
// snapshot named are counted, so a crafted link shows no made-up text.
func (s *server) restoredToasts(ctx context.Context, refs []world.SnapshotRef, drop []string) []Toast {
	var out []Toast
	for _, ref := range refs {
		sum, err := s.worlds.Get(ctx, ref.WorldID)
		if err != nil {
			continue
		}
		snap, err := s.worlds.Snapshot(ref.WorldID, ref.Name)
		if err != nil {
			continue
		}
		out = append(out, restoredDeletedToast(sum, snap, drop))
	}
	if len(out) <= maxNamedRestores {
		return out
	}
	link := i18n.LinkMsg{Href: PathWorlds, Text: i18n.M("worlds.deleted.restored_many.link")}
	return []Toast{{Text: i18n.M("worlds.deleted.restored_many", "count", len(out), "link", link), Drop: drop}}
}

// goneToast says how many worlds were deleted for good. The worlds are
// gone, so their names cannot be read again to show.
func goneToast(n int, drop []string) Toast {
	if n == 1 {
		return Toast{Text: i18n.M("worlds.deleted.gone"), Drop: drop}
	}
	return Toast{Text: i18n.M("worlds.deleted.gone_many", "count", n), Drop: drop}
}

// readRestoredMany reads restoredManyQuery's worlds and snapshots.
func readRestoredMany(r *http.Request) []world.SnapshotRef {
	var refs []world.SnapshotRef
	for _, v := range r.URL.Query()[restoredManyQuery] {
		if ref, ok := parseRef(v); ok && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}
