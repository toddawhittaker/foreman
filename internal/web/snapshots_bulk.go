package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Deleting several snapshots at once (SPEC 6.12). The ticked snapshots travel
// in a posted form, never in an address.
const (
	// PathSnapshotsReview takes the selection and answers with the page that
	// confirms it; PathSnapshotsDelete takes the confirmed one.
	PathSnapshotsReview = "/snapshots/review"
	PathSnapshotsDelete = "/snapshots/delete"

	// fieldSnap carries one ticked snapshot as "<world id>/<folder>";
	// fieldSelect carries the shortcut button that was pressed.
	fieldSnap   = "snap"
	fieldSelect = "select"
	// fieldWorld names the world's page a bulk delete started on; without
	// it the delete started on the Snapshots tab.
	fieldWorld = "world"

	// selectAutomatic ticks the snapshots retention may remove (SPEC 6.6),
	// in every world, or in one world as "automatic:<world id>".
	selectAutomatic = "automatic"
)

func refValue(id, snap string) string { return id + "/" + snap }

func parseRef(v string) (world.SnapshotRef, bool) {
	id, name, ok := strings.Cut(v, "/")
	if !ok || !world.ValidID(id) || !world.ValidSnapshotName(name) {
		return world.SnapshotRef{}, false
	}
	return world.SnapshotRef{WorldID: id, Name: name}, true
}

// DeleteItem is one snapshot on the bulk confirmation page.
type DeleteItem struct {
	WorldID   string
	WorldName string
	Snapshot  world.Snapshot
	// Rollback is the game version rollback would go back to, set when
	// this is the snapshot rollback restores (SPEC 10.4).
	Rollback string
	// Gone is true when the snapshot is already deleted, so there is
	// nothing left to do for it.
	Gone bool
	// Refusal says why the snapshot stays; zero when it can go.
	Refusal i18n.Msg
	// Failure says why a delete just attempted did not happen.
	Failure i18n.Msg
}

// TakenAt is when the snapshot was taken.
func (i DeleteItem) TakenAt() time.Time { return i.Snapshot.TakenAt }

// SnapshotBulkDeletePage confirms deleting the ticked snapshots (SPEC 6.12).
type SnapshotBulkDeletePage struct {
	Items []DeleteItem
	// Frees is what deleting the items that can go would free.
	Frees uint64
	// WorldID is the world's page the delete started on; empty when it
	// started on the Snapshots tab.
	WorldID string
	// Deleted holds when each snapshot just deleted was taken.
	Deleted []time.Time
	Error   i18n.Msg
	// sel is the selection the page confirms; its rule goes with the
	// confirmation, which then names only the snapshots ticked by hand.
	sel selection
}

// RollbackWarnings warn of each snapshot going that a rollback would
// restore, and Will is the confirm page's list of what the delete does; the
// delete_snapshots preview gives both (SPEC 6.12, 21.8).
func (p SnapshotBulkDeletePage) RollbackWarnings() []i18n.Msg {
	var out []i18n.Msg
	for _, it := range p.Going() {
		if it.Rollback != "" {
			out = append(out, i18n.M("worlds.snapshots.bulk.rollback", "label", snapshotLabelArg(it.Snapshot), "world", it.WorldName, "version", it.Rollback))
		}
	}
	return out
}

func (p SnapshotBulkDeletePage) Will() []i18n.Msg {
	return []i18n.Msg{i18n.M("worlds.snapshots.bulk.folders", "folder", i18n.Code("snapshots")),
		i18n.M("worlds.snapshots.bulk.frees", "size", i18n.Size(p.Frees)),
		i18n.M("worlds.snapshots.bulk.leaves")}
}

func (SnapshotBulkDeletePage) templateName() string { return "snapshotbulkdelete" }
func (p SnapshotBulkDeletePage) navItem() string {
	if p.WorldID != "" {
		return PathWorlds
	}
	return PathSnapshots
}
func (p SnapshotBulkDeletePage) hasErrors() bool { return !p.Error.IsZero() }

// Path is where the confirmation posts.
func (SnapshotBulkDeletePage) Path() string { return PathSnapshotsDelete }

// BackPath is where cancelling goes.
func (p SnapshotBulkDeletePage) BackPath() string {
	if p.WorldID != "" {
		return snapshotsPath(p.WorldID)
	}
	return PathSnapshots
}

// Value is what a snapshot's hidden field submits.
func (SnapshotBulkDeletePage) Value(i DeleteItem) string { return refValue(i.WorldID, i.Snapshot.Name) }

// ruled lists the items to go that the selection's rule covers.
func (p SnapshotBulkDeletePage) ruled() []DeleteItem {
	return slices.DeleteFunc(p.Going(), func(i DeleteItem) bool { return !p.sel.covers(i.WorldID, i.Snapshot) })
}

// Rule is the rule the confirmation posts; empty when it covers nothing
// that goes, and the snapshots are then all named.
func (p SnapshotBulkDeletePage) Rule() string {
	if len(p.ruled()) == 0 {
		return ""
	}
	return p.sel.rule
}

// Before limits the posted rule to the snapshots this page counted: an
// automatic snapshot taken after it stays (SPEC 6.12).
func (p SnapshotBulkDeletePage) Before() int64 {
	var newest time.Time
	for _, i := range p.ruled() {
		if i.TakenAt().After(newest) {
			newest = i.TakenAt()
		}
	}
	return newest.UnixNano()
}

// Skips are the posted rule's exceptions: the boxes unticked under it, and
// the snapshots it covers that stay, which the page does not offer to delete.
func (p SnapshotBulkDeletePage) Skips() []string {
	if p.Rule() == "" {
		return nil
	}
	var out []string
	for _, ref := range p.sel.skips {
		out = append(out, refValue(ref.WorldID, ref.Name))
	}
	for _, i := range p.Staying() {
		if p.sel.covers(i.WorldID, i.Snapshot) {
			out = append(out, p.Value(i))
		}
	}
	return out
}

// Named lists the items to go that the confirmation names one by one.
func (p SnapshotBulkDeletePage) Named() []DeleteItem {
	if p.Rule() == "" {
		return p.Going()
	}
	return slices.DeleteFunc(p.Going(), func(i DeleteItem) bool { return p.sel.covers(i.WorldID, i.Snapshot) })
}

// Going lists the items that can be deleted.
func (p SnapshotBulkDeletePage) Going() []DeleteItem {
	return slices.DeleteFunc(slices.Clone(p.Items), func(i DeleteItem) bool { return !i.Refusal.IsZero() || i.Gone })
}

// Staying lists the items that cannot be deleted now.
func (p SnapshotBulkDeletePage) Staying() []DeleteItem {
	return slices.DeleteFunc(slices.Clone(p.Items), func(i DeleteItem) bool { return i.Refusal.IsZero() || i.Gone })
}

// AlreadyGone lists the items whose snapshot was deleted before this page.
func (p SnapshotBulkDeletePage) AlreadyGone() []DeleteItem {
	return slices.DeleteFunc(slices.Clone(p.Items), func(i DeleteItem) bool { return !i.Gone })
}

// Heading names what the page asks.
func (p SnapshotBulkDeletePage) Heading() i18n.Msg {
	n := len(p.Going())
	if n == 0 {
		return i18n.M("worlds.snapshots.bulk.heading_none")
	}
	return i18n.M("worlds.snapshots.bulk.heading", "count", n)
}

// Question asks the heading's question above the confirmation.
func (p SnapshotBulkDeletePage) Question() i18n.Msg {
	return i18n.M("worlds.snapshots.bulk.question", "count", len(p.Going()))
}

// bulkPlan examines the named snapshots without a request: what can go,
// what stays and why, and what is already gone. The MCP delete tool uses
// it too. WorldID, which says where the page came from, is left empty.
func (s *server) bulkPlan(ctx context.Context, refs []world.SnapshotRef) (SnapshotBulkDeletePage, error) {
	count, err := s.worlds.CountSnapshots()
	if err != nil {
		return SnapshotBulkDeletePage{}, err
	}
	return s.planFrom(ctx, count, refs), nil
}

// planFrom is bulkPlan over a count already made.
func (s *server) planFrom(ctx context.Context, count *world.SnapshotCount, refs []world.SnapshotRef) SnapshotBulkDeletePage {
	have := map[world.SnapshotRef]world.Snapshot{}
	for _, u := range count.Snapshots() {
		have[world.SnapshotRef{WorldID: u.WorldID, Name: u.Name}] = u.Snapshot
	}
	// A world's name and rollback point are read once for all its snapshots.
	type worldInfo struct{ name, rollback, rollbackSnap string }
	worlds := map[string]worldInfo{}
	info := func(ref world.SnapshotRef) worldInfo {
		if wi, ok := worlds[ref.WorldID]; ok {
			return wi
		}
		var wi worldInfo
		if sum, err := s.worlds.Get(ctx, ref.WorldID); err == nil {
			wi.name = sum.Name
			if target, version, err := s.worlds.RollbackTarget(ref.WorldID); err == nil {
				wi.rollbackSnap, wi.rollback = target.Name, version
			}
		} else {
			// The name is read from any one of the world's snapshots that
			// still exists; one already gone cannot give it.
			wi.name = ref.WorldID
			for _, other := range refs {
				if _, ok := have[other]; ok && other.WorldID == ref.WorldID {
					wi.name = s.worlds.SnapshotWorldName(other.WorldID, other.Name)
					break
				}
			}
		}
		worlds[ref.WorldID] = wi
		return wi
	}
	p := SnapshotBulkDeletePage{}
	var going []world.SnapshotRef
	for _, ref := range refs {
		snap, found := have[ref]
		wi := info(ref)
		item := DeleteItem{WorldID: ref.WorldID, WorldName: wi.name, Snapshot: world.Snapshot{Name: ref.Name}}
		switch {
		case !found:
			item.Gone = true
			// A name that holds no date leaves TakenAt zero, and the page shows the name.
			item.Snapshot.TakenAt, _ = world.SnapshotNameTime(ref.Name)
		case s.operationRunning(ref.WorldID):
			item.Snapshot = snap
			item.Refusal = msgOperationRunning()
		default:
			item.Snapshot = snap
			if wi.rollbackSnap == ref.Name {
				item.Rollback = wi.rollback
			}
			going = append(going, ref)
		}
		p.Items = append(p.Items, item)
	}
	p.Frees = count.Frees(going)
	return p
}

// bulkWorld reads the world's page a bulk delete started on.
func bulkWorld(r *http.Request) string {
	if id := r.PostForm.Get(fieldWorld); world.ValidID(id) {
		return id
	}
	return ""
}

// handleSnapshotsReview keeps the posted selection and sends the browser to
// the page that confirms it, so a reload does not post again.
func (s *server) handleSnapshotsReview(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sel := readSelection(r)
	if sel.empty() {
		p := SnapshotBulkDeletePage{WorldID: bulkWorld(r), Error: i18n.M("worlds.snapshots.bulk.nothing_ticked")}
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	token := s.selections.keep(u.ID, keptSelection{sel: sel, world: bulkWorld(r)})
	http.Redirect(w, r, selectionPath(PathSnapshotsReview, token), http.StatusSeeOther)
}

// handleSnapshotsReviewPage confirms a kept selection, counted again now: a
// rule takes in the snapshots it covers at this moment. A selection that
// has expired sends the browser back to the Snapshots tab.
func (s *server) handleSnapshotsReviewPage(w http.ResponseWriter, r *http.Request, u store.User) {
	k, ok := s.keptFor(r, u.ID)
	if !ok {
		http.Redirect(w, r, PathSnapshots, http.StatusSeeOther)
		return
	}
	count, err := s.worlds.CountSnapshots()
	if err != nil {
		s.fail(w, r, "read snapshots", err)
		return
	}
	refs := k.sel.resolve(count)
	p := s.planFrom(r.Context(), count, refs)
	p.WorldID, p.sel = k.world, k.sel
	status := http.StatusOK
	switch res := k.result; {
	case res != nil:
		for i, item := range p.Items {
			p.Items[i].Failure = res.failures[world.SnapshotRef{WorldID: item.WorldID, Name: item.Snapshot.Name}]
		}
		p.Deleted, p.Error, status = deletedTimes(res.deleted), res.err, res.status
	case len(refs) == 0:
		p.Error = i18n.M("worlds.snapshots.bulk.nothing_ticked")
	}
	s.page(w, r, status, u.Username, p)
}

// failureText says in plain words why one delete did not happen, logging a
// fault whose detail the page must not carry.
func (s *server) failureText(r *http.Request, err error) (text i18n.Msg, fault bool) {
	if reason, busy := busyReason(err); busy {
		return reason, false
	}
	s.log.Error("delete snapshot", "method", r.Method, "path", r.URL.Path, "error", err)
	return i18n.M("worlds.snapshots.bulk.delete_failed"), true
}

// deleteBulk deletes the snapshots in p that can go, one at a time, each
// audited before it is removed (SPEC 6.12). It returns the names deleted
// (a snapshot already gone counts, since that is what was asked), the refs
// that stayed, why each stayed, and whether any failure was a fault.
// failure words a delete error and says whether it was a fault. It does not
// stop at a failure and does not undo the deletes already done.
func (s *server) deleteBulk(ctx context.Context, by game.Actor, p SnapshotBulkDeletePage, failure func(error) (i18n.Msg, bool)) (
	deleted []string, stayed []world.SnapshotRef, failures map[world.SnapshotRef]i18n.Msg, fault bool) {
	failures = map[world.SnapshotRef]i18n.Msg{}
	for _, item := range p.Items {
		ref := world.SnapshotRef{WorldID: item.WorldID, Name: item.Snapshot.Name}
		if !item.Refusal.IsZero() {
			stayed = append(stayed, ref)
			continue
		}
		// A snapshot already gone is what the person asked for, so a
		// resubmitted form ends on the Done page.
		var err error
		if !item.Gone {
			err = s.deleteSnapshot(ctx, by, ref.WorldID, ref.Name)
		}
		if err == nil || errors.Is(err, world.ErrNoSnapshot) {
			deleted = append(deleted, ref.Name)
			continue
		}
		var bad bool
		failures[ref], bad = failure(err)
		fault = fault || bad
		stayed = append(stayed, ref)
	}
	return deleted, stayed, failures, fault
}

// handleSnapshotsDelete deletes the confirmed snapshots one at a time, each
// audited before it is removed. A failure does not undo the deletes already
// done; the browser is sent to a page that lists what stayed and why
// (SPEC 6.12). A rule is counted again here, limited to the snapshots the
// confirmation counted.
func (s *server) handleSnapshotsDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sel, from := readSelection(r), bulkWorld(r)
	if sel.empty() {
		p := SnapshotBulkDeletePage{WorldID: from, Error: i18n.M("worlds.snapshots.bulk.nothing_deleted_unticked")}
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	count, err := s.worlds.CountSnapshots()
	if err != nil {
		s.fail(w, r, "read snapshots", err)
		return
	}
	to := PathSnapshots
	if from != "" {
		to = snapshotsPath(from)
	}
	refs := sel.resolve(count)
	if len(refs) == 0 {
		// Only a rule names nothing: what it covered is gone, as a second
		// submit of the same page finds.
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	p := s.planFrom(r.Context(), count, refs)
	p.WorldID = from
	deleted, stayed, failures, fault := s.deleteBulk(r.Context(), actor(u), p, func(err error) (i18n.Msg, bool) {
		return s.failureText(r, err)
	})
	if len(stayed) == 0 {
		http.Redirect(w, r, to+"?"+removedQuery(len(deleted)), http.StatusSeeOther)
		return
	}
	res := &bulkResult{failures: failures, deleted: deleted, status: http.StatusConflict,
		err: i18n.M("worlds.snapshots.bulk.some_stayed", "failed", len(stayed), "count", len(refs))}
	if len(deleted) == 0 {
		res.err = i18n.M("worlds.snapshots.bulk.none_deleted")
	}
	if fault {
		res.status = http.StatusInternalServerError
	}
	token := s.selections.keep(u.ID, keptSelection{sel: selection{refs: stayed}, world: from, result: res})
	http.Redirect(w, r, selectionPath(PathSnapshotsReview, token), http.StatusSeeOther)
}
