package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// PathDeleteForGood confirms removing a deleted world's snapshots for good
// (SPEC 5.10).
const PathDeleteForGood = PathDeleted + "/{id}/delete"

func deleteForGoodPath(id string) string { return PathDeleted + "/" + id + "/delete" }

// The audit actions of removing a deleted world for good (SPEC 12.9): by an
// admin, and by Foreman 30 days after the delete.
const (
	AuditWorldDeleteForGood = "world-delete-for-good"
	AuditWorldPurge         = "world-purge"
)

// foremanActor is who Foreman's own sweeps are recorded as.
var foremanActor = game.Actor{Username: "Foreman"}

func (s *server) deletedRoutes() {
	s.mux.HandleFunc("GET "+PathDeleted, s.requireUser(s.handleDeleted))
	s.mux.HandleFunc("GET "+PathDeleteForGood, s.requireUser(s.handleDeleteForGoodForm))
	s.mux.HandleFunc("POST "+PathDeleteForGood, s.requireUser(s.handleDeleteForGood))
	s.deletedBulkRoutes()
}

// DeletedPage lists deleted worlds, each with the snapshots that remain and
// when they go for good (SPEC 5.10, 6.6, DESIGN 8.3).
type DeletedPage struct {
	Worlds []world.DeletedWorld
	// More is true when rows past maxListRows are hidden for some world.
	More bool
	// Gone is how many of the worlds just deleted for good are really gone,
	// for the message.
	Gone int
	// Restored says the restores begun here were done, each linking its
	// world (SPEC 6.5, 17.9).
	Restored []Toast
	// Results say what a bulk action that did not all work did, world by
	// world.
	Results []Toast
}

func (DeletedPage) templateName() string { return "deleted" }
func (DeletedPage) navItem() string      { return PathWorlds }

// WorldsPath links back to the world list.
func (DeletedPage) WorldsPath() string { return PathWorlds }

// AllPath shows every snapshot.
func (DeletedPage) AllPath() string { return PathDeleted + "?all=1" }

// RestorePath is the confirmation page for one snapshot. The restore
// returns here (SPEC 6.5).
func (DeletedPage) RestorePath(id, snap string) string {
	return withReturn(restorePath(id, snap), PathDeleted)
}

// RestoreReviewPath and ForgetReviewPath confirm the ticked worlds.
func (DeletedPage) RestoreReviewPath() string { return PathDeletedRestoreReview }
func (DeletedPage) ForgetReviewPath() string  { return PathDeletedForgetReview }

// DeleteForGoodPath is the confirmation page for removing a world for good.
func (DeletedPage) DeleteForGoodPath(id string) string { return deleteForGoodPath(id) }

func (p DeletedPage) toasts() []Toast {
	var out []Toast
	if p.Gone > 0 {
		out = append(out, goneToast(p.Gone, []string{goneManyQuery}))
	}
	out = append(out, p.Restored...)
	return append(out, p.Results...)
}

func (s *server) handleDeleted(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := s.deletedPage(r)
	if err != nil {
		s.fail(w, r, "list deleted worlds", err)
		return
	}
	// A crafted link cannot claim a live or listed world is gone. The
	// message does not name the world, so the link carries no text to show.
	seen := map[string]bool{}
	for _, id := range r.URL.Query()[goneManyQuery] {
		if !seen[id] && s.worlds.GoneForGood(id) {
			p.Gone++
		}
		seen[id] = true
	}
	if sum, snap, ok := s.restoredFacts(r); ok {
		p.Restored = append(p.Restored, restoredDeletedToast(sum, snap, dropRestored))
	}
	p.Restored = append(p.Restored, s.restoredToasts(r.Context(), readRestoredMany(r), []string{restoredManyQuery})...)
	s.page(w, r, http.StatusOK, u.Username, p)
}

// deletedPage lists the deleted worlds, each cut to maxListRows snapshots
// unless r asks for all.
func (s *server) deletedPage(r *http.Request) (DeletedPage, error) {
	list, err := s.worlds.Deleted()
	if err != nil {
		return DeletedPage{}, err
	}
	p := DeletedPage{Worlds: list}
	if r.URL.Query().Get("all") == "" {
		for i := range p.Worlds {
			if len(p.Worlds[i].Snapshots) > maxListRows {
				p.Worlds[i].Snapshots, p.More = p.Worlds[i].Snapshots[:maxListRows], true
			}
		}
	}
	return p, nil
}

// DeleteForGoodPage confirms removing a deleted world's snapshots for good
// (SPEC 5.10, DESIGN 7.4).
type DeleteForGoodPage struct {
	World world.DeletedWorld
	// Bytes is the size of its snapshots; Frees is what removing them frees
	// (SPEC 6.6).
	Bytes, Frees uint64
	// ConfirmName refills the typed name after a mistake.
	ConfirmName string
	NameError   i18n.Msg
	// Error says why nothing was removed.
	Error i18n.Msg
}

// Will is the confirm page's list of what deleting for good does, which the
// delete_world_for_good preview gives too (SPEC 5.10, 21.8).
func (p DeleteForGoodPage) Will() []i18n.Msg {
	return []i18n.Msg{
		i18n.M("worlds.deleted.forgood.removes", "count", p.Count(), "folder", i18n.Code("snapshots/"+p.World.ID), "size", i18n.Size(p.Bytes)),
		i18n.M("worlds.deleted.forgood.frees", "size", i18n.Size(p.Frees)),
		i18n.M("worlds.deleted.forgood.undo"),
	}
}

func (DeleteForGoodPage) templateName() string { return "deleteforgood" }
func (DeleteForGoodPage) navItem() string      { return PathWorlds }

func (p DeleteForGoodPage) toasts() []Toast { return errorToast(p.Error) }

func (p DeleteForGoodPage) hasErrors() bool { return !p.NameError.IsZero() || !p.Error.IsZero() }

// Problems lists the name field's error for the summary.
func (p DeleteForGoodPage) Problems() []Problem {
	return problems(Problem{"confirm-name", p.NameError})
}

// Path is where the confirmation posts.
func (p DeleteForGoodPage) Path() string { return deleteForGoodPath(p.World.ID) }

// BackPath is where cancelling goes.
func (DeleteForGoodPage) BackPath() string { return PathDeleted }

// Count is how many snapshots go.
func (p DeleteForGoodPage) Count() int { return len(p.World.Snapshots) }

// deleteForGoodPage reads the deleted world in the path, answering the
// request itself with 404 when it is not one.
func (s *server) deleteForGoodPage(w http.ResponseWriter, r *http.Request, u store.User) (DeleteForGoodPage, bool) {
	p, err := s.deleteForGoodFacts(r.PathValue("id"))
	if err != nil {
		s.notFoundOrFail(w, r, u, "read deleted world", err)
		return DeleteForGoodPage{}, false
	}
	return p, true
}

// deleteForGoodFacts is what the confirmation shows about a deleted world.
func (s *server) deleteForGoodFacts(id string) (DeleteForGoodPage, error) {
	if !world.ValidID(id) {
		return DeleteForGoodPage{}, world.ErrNotDeleted
	}
	list, err := s.worlds.Deleted()
	if err != nil {
		return DeleteForGoodPage{}, err
	}
	for _, d := range list {
		if d.ID != id {
			continue
		}
		count, err := s.worlds.CountWorldSnapshots(id)
		if err != nil {
			return DeleteForGoodPage{}, err
		}
		p := DeleteForGoodPage{World: d, Frees: count.Total()}
		for _, sn := range count.Snapshots() {
			p.Bytes += sn.DiskSize()
		}
		return p, nil
	}
	return DeleteForGoodPage{}, world.ErrNotDeleted
}

func (s *server) handleDeleteForGoodForm(w http.ResponseWriter, r *http.Request, u store.User) {
	p, ok := s.deleteForGoodPage(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// handleDeleteForGood removes a deleted world's snapshots once its name is
// typed (SPEC 5.10). A refusal shows the confirmation again with the reason.
func (s *server) handleDeleteForGood(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, ok := s.deleteForGoodPage(w, r, u)
	if !ok {
		return
	}
	p.ConfirmName = r.PostFormValue("confirm_name")
	err := s.deleteForGood(r.Context(), actor(u), p.World.ID, p.ConfirmName)
	if err == nil {
		http.Redirect(w, r, PathDeleted+"?"+url.Values{goneManyQuery: {p.World.ID}}.Encode(), http.StatusSeeOther)
		return
	}
	if errors.Is(err, world.ErrWrongName) {
		p.NameError = i18n.M("worlds.delete.wrong_name", "name", p.World.Name)
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	if reason, busy := busyReason(err); busy {
		p.Error = reason
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	s.notFoundOrFail(w, r, u, "delete a world for good", err)
}

// deleteForGood removes every snapshot of a deleted world whose name was
// typed, recording world-delete-for-good first (SPEC 5.10, 12.9).
func (s *server) deleteForGood(ctx context.Context, by game.Actor, id, typedName string) error {
	return s.forgetWorld(id, func(d world.DeletedWorld) error {
		if typedName != d.Name {
			return world.ErrWrongName
		}
		return s.addAudit(ctx, by, AuditWorldDeleteForGood, id, forgetDetail(d))
	})
}

// forgetDetail is the detail of world-delete-for-good and world-purge. The
// record is written before the snapshots go, so it says they were requested.
func forgetDetail(d world.DeletedWorld) string {
	return fmt.Sprintf("%s: requested; snapshots: %d", d.Name, len(d.Snapshots))
}

// forgetWorld removes every snapshot of a deleted world. before runs once
// the world is held: it checks the request and records it, and nothing is
// removed when it fails (SPEC 12.9). It is refused while server control
// works on the world.
func (s *server) forgetWorld(id string, before func(world.DeletedWorld) error) error {
	if s.operationRunning(id) {
		return errOperationRunning
	}
	err := s.worlds.DeleteForGood(id, before)
	if err == nil {
		s.runs.snapshotsChanged()
	}
	return err
}

// errNotDue stops a purge of a world whose 30 days are no longer up, as
// when it was restored and deleted again meanwhile.
var errNotDue = errors.New("not due")

// sweepPurges times each deleted world that has no delete time yet, then
// removes the snapshots of each whose 30 days are up, recording world-purge
// for each (SPEC 6.6). A world that cannot go now is tried again at the
// next sweep; a retry after world-purge was recorded is logged, not
// recorded again.
func (s *server) sweepPurges(ctx context.Context) {
	if err := s.worlds.StampDeleteTimes(); err != nil && ctx.Err() == nil {
		s.log.Error("time deleted worlds", "error", err)
	}
	now := s.now()
	due, err := s.worlds.DuePurges(now)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("find deleted worlds to purge", "error", err)
		}
		return
	}
	audited := map[string]bool{}
	for _, d := range due {
		recorded := false
		err := s.forgetWorld(d.ID, func(held world.DeletedWorld) error {
			if !held.PurgeDue(now) {
				return errNotDue
			}
			if s.purgeAudited[held.ID] {
				s.log.Warn("retrying the purge of a deleted world", "world", held.ID)
				return nil
			}
			if err := s.addAudit(ctx, foremanActor, AuditWorldPurge, held.ID, forgetDetail(held)); err != nil {
				return err
			}
			recorded = true
			return nil
		})
		switch {
		case err == nil, errors.Is(err, errNotDue), errors.Is(err, world.ErrNotDeleted):
		case recorded || s.purgeAudited[d.ID]:
			audited[d.ID] = true
		}
		if _, busy := busyReason(err); err != nil && !busy && !errors.Is(err, errNotDue) && !errors.Is(err, world.ErrNotDeleted) && ctx.Err() == nil {
			s.log.Error("purge a deleted world", "world", d.ID, "error", err)
		}
	}
	// A world no longer due, or purged, needs a fresh record next time.
	s.purgeAudited = audited
}
