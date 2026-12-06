package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Routes for every world's snapshots and for deleting one (SPEC 6.12).
const (
	PathSnapshots      = "/snapshots"
	PathSnapshotDelete = "/worlds/{id}/snapshots/{snap}/delete"
)

// AuditSnapshotDelete is the audit action for a deleted snapshot (SPEC 6.12).
const AuditSnapshotDelete = "snapshot-delete"

// fromAll marks a restore or delete started from the Snapshots tab, so it
// keeps that area highlighted and returns there.
const fromAll = "all"

func snapshotDeletePath(id, snap string) string {
	return snapshotsPath(id) + "/" + snap + "/delete"
}

// SnapshotRow is one snapshot on the Snapshots tab.
type SnapshotRow struct {
	world.SnapshotUse
	// Ticked is true when the snapshot's box starts ticked, and Ruled when
	// the page's Rule covers it, so the list posts it as the rule.
	Ticked bool
	Ruled  bool
}

// SnapshotGroup is one world's rows on the Snapshots tab.
type SnapshotGroup struct {
	WorldID   string
	WorldName string
	// Known is false for a deleted world, which has no page to link to.
	Known bool
	// Adds is the space this world's snapshots add (SPEC 6.6).
	Adds uint64
	Rows []SnapshotRow
}

// AllSnapshotsPage lists every world's snapshots and their disk use
// (SPEC 6.12).
type AllSnapshotsPage struct {
	// Restored says a restore begun here was done (restoredToast).
	Restored []Toast
	Groups   []SnapshotGroup
	// AddBytes is the space all snapshots add: what deleting every one of
	// them would free.
	AddBytes  uint64
	FreeBytes uint64
	// Rule is the selection's rule, which the list posts in place of the
	// names it covers.
	Rule string
	// TickNote says what a shortcut button ticked; zero when none was pressed
	// or it ticked nothing, which TickToasts say.
	TickNote i18n.Msg
	// TickToasts say a shortcut button found nothing to tick.
	TickToasts []Toast
	// Deleted holds when each snapshot the last delete removed was taken.
	Deleted []time.Time
	// Removed is how many snapshots the last bulk delete removed.
	Removed int
}

func (AllSnapshotsPage) templateName() string { return "allsnapshots" }
func (AllSnapshotsPage) navItem() string      { return PathSnapshots + navPage }

// DeletePath is the confirmation page for one snapshot.
func (AllSnapshotsPage) DeletePath(id, snap string) string {
	return snapshotDeletePath(id, snap) + "?from=" + fromAll
}

// RestorePath is the confirmation page for restoring one snapshot.
func (AllSnapshotsPage) RestorePath(id, snap string) string {
	return restorePath(id, snap) + "?from=" + fromAll
}

// WorldPath is the world's page.
func (AllSnapshotsPage) WorldPath(id string) string { return worldPath(id) }

// BulkValue is what a snapshot's checkbox submits.
func (AllSnapshotsPage) BulkValue(id, snap string) string { return refValue(id, snap) }

// SelectPath is where the shortcut buttons post back to.
func (AllSnapshotsPage) SelectPath() string { return PathSnapshots + "/select" }

// BulkPath is where the ticked snapshots post to be confirmed.
func (AllSnapshotsPage) BulkPath() string { return PathSnapshotsReview }

// SelectWorld is the value of one world's "select all automatic" button.
func (AllSnapshotsPage) SelectWorld(id string) string { return selectAutomatic + ":" + id }

// SelectAll is the value of the button that ticks every world's automatic snapshots.
func (AllSnapshotsPage) SelectAll() string { return selectAutomatic }

// SnapshotDeletePage confirms deleting one snapshot (SPEC 6.12).
type SnapshotDeletePage struct {
	WorldID   string
	WorldName string
	Snapshot  world.Snapshot
	Frees     uint64
	// Rollback is the game version rollback would go back to, set when this
	// is the snapshot rollback restores (SPEC 10.4).
	Rollback string
	// FromAll is true when the delete started on the Snapshots tab.
	FromAll bool
	Error   i18n.Msg
}

func (SnapshotDeletePage) templateName() string { return "snapshotdelete" }
func (p SnapshotDeletePage) navItem() string {
	if p.FromAll {
		return PathSnapshots
	}
	return PathWorlds
}
func (p SnapshotDeletePage) hasErrors() bool { return !p.Error.IsZero() }

// Path is where the confirmation posts.
func (p SnapshotDeletePage) Path() string { return snapshotDeletePath(p.WorldID, p.Snapshot.Name) }

// BackPath is where cancelling goes.
func (p SnapshotDeletePage) BackPath() string {
	if p.FromAll {
		return PathSnapshots
	}
	return snapshotsPath(p.WorldID)
}

// DeletePath is the delete confirmation for one snapshot of this world.
func (p SnapshotsPage) DeletePath(snap string) string { return snapshotDeletePath(p.WorldID, snap) }

// SelectPath is where the shortcut button posts back to.
func (p SnapshotsPage) SelectPath() string { return snapshotsPath(p.WorldID) + "/select" }

// BulkPath is where the ticked snapshots post to be confirmed.
func (SnapshotsPage) BulkPath() string { return PathSnapshotsReview }

// SelectAll is the value of the button that ticks this world's automatic snapshots.
func (p SnapshotsPage) SelectAll() string {
	return selectAutomatic + selectionWorldSeparator + p.WorldID
}

func (s *server) allSnapshotRoutes() {
	s.mux.HandleFunc("GET "+PathSnapshots, s.requireUser(s.handleAllSnapshots))
	s.mux.HandleFunc("GET "+PathSnapshotDelete, s.requireUser(s.handleSnapshotDeleteForm))
	s.mux.HandleFunc("POST "+PathSnapshotDelete, s.requireUser(s.handleSnapshotDelete))
	s.mux.HandleFunc("POST "+PathSnapshotsReview, s.requireUser(s.handleSnapshotsReview))
	s.mux.HandleFunc("GET "+PathSnapshotsReview, s.requireUser(s.handleSnapshotsReviewPage))
	// A shortcut button posts the ticked boxes and gets the list again with
	// its boxes ticked; it changes nothing.
	s.mux.HandleFunc("POST "+PathSnapshots+"/select", s.requireUser(s.handleSelect))
	s.mux.HandleFunc("POST "+PathWorldSnapshots+"/select", s.requireUser(s.handleSelect))
	s.mux.HandleFunc("POST "+PathSnapshotsDelete, s.requireUser(s.handleSnapshotsDelete))
}

// handleSelect keeps the posted selection and sends the browser back to the
// list it came from, which draws it, so a reload does not post again.
func (s *server) handleSelect(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	sel, to := readSelection(r), PathSnapshots
	if id := r.PathValue("id"); id != "" {
		if !world.ValidID(id) {
			s.notFound(w, r, u)
			return
		}
		sel, to = sel.within(id), snapshotsPath(id)
	}
	http.Redirect(w, r, selectionPath(to, s.selections.keep(u.ID, keptSelection{sel: sel})), http.StatusSeeOther)
}

func (s *server) handleAllSnapshots(w http.ResponseWriter, r *http.Request, u store.User) {
	count, err := s.worlds.CountSnapshots()
	if err != nil {
		s.fail(w, r, "list snapshots", err)
		return
	}
	free, err := world.FreeBytes(s.worlds.Dirs().Snapshots)
	if err != nil {
		s.fail(w, r, "read free space", err)
		return
	}
	names := map[string]string{}
	if worlds, err := s.worlds.List(r.Context()); err == nil {
		for _, sum := range worlds {
			names[sum.ID] = sum.Name
		}
	}
	k, _ := s.keptFor(r, u.ID)
	sel, adds := k.sel, count.WorldAdds()
	p := AllSnapshotsPage{AddBytes: count.Total(), FreeBytes: free, Rule: sel.rule}
	automatic := 0
	for _, sn := range count.Snapshots() {
		if n := len(p.Groups); n == 0 || p.Groups[n-1].WorldID != sn.WorldID {
			name, known := names[sn.WorldID]
			if !known {
				// A deleted world's snapshots stay (SPEC 6.6).
				name = s.worlds.SnapshotWorldName(sn.WorldID, sn.Name)
			}
			p.Groups = append(p.Groups, SnapshotGroup{WorldID: sn.WorldID, WorldName: name, Known: known, Adds: adds[sn.WorldID]})
		}
		g := &p.Groups[len(p.Groups)-1]
		ticked := sel.ticks(sn.WorldID, sn.Snapshot)
		g.Rows = append(g.Rows, SnapshotRow{SnapshotUse: sn, Ticked: ticked, Ruled: sel.covers(sn.WorldID, sn.Snapshot)})
		if ticked && sn.Automatic() {
			automatic++
		}
	}
	p.TickNote, p.TickToasts = sel.tickNote(automatic), sel.tickToast(automatic)
	p.Deleted = deletedTimes(r.URL.Query()["deleted"])
	p.Removed = removedCount(r)
	p.Restored = s.restoredToast(r)
	s.page(w, r, http.StatusOK, u.Username, p)
}

// snapshotDeleteTarget reads the world and snapshot in the path, answering
// the request itself with 404 when either is missing or malformed.
func (s *server) snapshotDeleteTarget(w http.ResponseWriter, r *http.Request, u store.User) (SnapshotDeletePage, bool) {
	id, name := r.PathValue("id"), r.PathValue("snap")
	if !world.ValidID(id) || !world.ValidSnapshotName(name) {
		s.notFound(w, r, u)
		return SnapshotDeletePage{}, false
	}
	snap, err := s.worlds.Snapshot(id, name)
	if err != nil {
		s.notFoundOrFail(w, r, u, "read snapshot", err)
		return SnapshotDeletePage{}, false
	}
	p := SnapshotDeletePage{WorldID: id, Snapshot: snap, FromAll: r.FormValue("from") == fromAll}
	sum, err := s.worlds.Get(r.Context(), id)
	if err == nil {
		p.WorldName = sum.Name
		if target, version, err := s.worlds.RollbackTarget(id); err == nil && target.Name == name {
			p.Rollback = version
		}
	} else {
		p.WorldName = s.worlds.SnapshotWorldName(id, name)
	}
	count, err := s.worlds.CountWorldSnapshots(id)
	if err != nil {
		s.fail(w, r, "read snapshot size", err)
		return SnapshotDeletePage{}, false
	}
	p.Frees = count.Frees([]world.SnapshotRef{{WorldID: id, Name: name}})
	return p, true
}

func (s *server) handleSnapshotDeleteForm(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.snapshotDeleteTarget(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// errOperationRunning refuses a delete while server control works on the
// world, since a restore or update there may need the snapshot.
var errOperationRunning = errors.New("an operation is running on this world. Wait for it to finish, then try again")

// busyReason says why a snapshot delete is refused for err, when err is a
// busy world.
func busyReason(err error) (i18n.Msg, bool) {
	switch {
	case errors.Is(err, errOperationRunning):
		return msgOperationRunning(), true
	case errors.Is(err, world.ErrBusy):
		return msgBusy(), true
	}
	return i18n.Msg{}, false
}

func (s *server) operationRunning(id string) bool {
	op := s.game.Status(id).Operation
	return op != nil && !op.Done
}

// deleteSnapshot deletes one snapshot of a world. The audit entry is
// written before anything is removed, and if it cannot be written nothing
// is removed (SPEC 6.12, 12.9).
func (s *server) deleteSnapshot(ctx context.Context, by game.Actor, id, name string) error {
	if s.operationRunning(id) {
		return errOperationRunning
	}
	err := s.worlds.DeleteSnapshot(id, name, func(sn world.Snapshot) error {
		return s.addAudit(ctx, by, AuditSnapshotDelete, id, fmt.Sprintf("%s (%s, %s)", sn.Name, sn.Label, sn.Reason))
	})
	if err == nil {
		s.runs.snapshotsChanged()
	}
	return err
}

// handleSnapshotDelete deletes one snapshot after the confirmation
// (SPEC 6.12).
func (s *server) handleSnapshotDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, ok := s.snapshotDeleteTarget(w, r, u)
	if !ok {
		return
	}
	err := s.deleteSnapshot(r.Context(), actor(u), p.WorldID, p.Snapshot.Name)
	if err == nil {
		to := snapshotsPath(p.WorldID)
		if p.FromAll {
			to = PathSnapshots
		}
		http.Redirect(w, r, to+"?"+deletedQuery(p.Snapshot.Name), http.StatusSeeOther)
		return
	}
	reason, refused := busyReason(err)
	if !refused {
		s.notFoundOrFail(w, r, u, "delete snapshot", err)
		return
	}
	p.Error = i18n.M("worlds.snapshots.delete.nothing", "reason", reason)
	s.page(w, r, http.StatusConflict, u.Username, p)
}

// deletedQuery names the deleted snapshot for the page the delete returns
// to, which says what went from its folder name alone.
func deletedQuery(name string) string {
	return url.Values{"deleted": {name}}.Encode()
}

// removedQuery tells a snapshot list how many snapshots a bulk delete removed,
// so the address stays short however many were ticked.
func removedQuery(n int) string { return "removed=" + strconv.Itoa(n) }

// removedCount reads removedQuery; zero when it is absent or not a count.
func removedCount(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("removed"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// deletedTimes reads when the deleted snapshots were taken from their
// folder names alone, since the snapshots themselves are gone.
func deletedTimes(names []string) []time.Time {
	var out []time.Time
	for _, name := range names {
		if t, ok := world.SnapshotNameTime(name); ok {
			out = append(out, t)
		}
	}
	return out
}
