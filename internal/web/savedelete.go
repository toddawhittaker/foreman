package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// AuditSaveDelete is the audit action for a deleted save (SPEC 5.11, 12.9).
const AuditSaveDelete = "save-delete"

// patternSaveDelete confirms and deletes one save (SPEC 5.11).
const patternSaveDelete = patternSave + "/delete"

// Address parameters of the saves page after a delete: the file, and the
// snapshot taken before it.
const (
	savesDeletedParam = "deleted"
	savesUndoParam    = "snapshot"
)

func (s *server) saveDeleteRoutes() {
	s.mux.HandleFunc("GET "+patternSaveDelete, s.requireUser(s.handleSaveDeleteForm))
	s.mux.HandleFunc("POST "+patternSaveDelete, s.requireUser(s.handleSaveDelete))
}

// saveDeletePath is the confirmation for deleting one save.
func saveDeletePath(id, name string) string { return saveHref(id, name) + "/delete" }

// SaveDeletePage confirms deleting one save (SPEC 5.11).
type SaveDeletePage struct {
	WorldID   string
	WorldName string
	Save      SaveRow
	// LoadsNext is true when the save is the one chosen to load next.
	LoadsNext bool
	Error     i18n.Msg
}

func (SaveDeletePage) templateName() string { return "savedelete" }
func (SaveDeletePage) navItem() string      { return PathWorlds }
func (p SaveDeletePage) hasErrors() bool    { return !p.Error.IsZero() }
func (p SaveDeletePage) toasts() []Toast    { return errorToast(p.Error) }

// Path is where the confirmation posts; BackPath is where cancelling goes.
func (p SaveDeletePage) Path() string     { return saveDeletePath(p.WorldID, p.Save.Name) }
func (p SaveDeletePage) BackPath() string { return savesPath(p.WorldID) }

// saveDeleteTarget reads the world and the save in the address, answering
// the request itself with 404 when either is missing. Only a save the page
// lists can be named, so a partial `.tmp.zip` save never gets this far
// (SPEC 5.11).
func (s *server) saveDeleteTarget(w http.ResponseWriter, r *http.Request, u store.User) (SaveDeletePage, bool) {
	id, name := r.PathValue("id"), r.PathValue("name")
	list, err := s.worlds.Saves(id)
	if err != nil {
		s.notFoundOrFail(w, r, u, "list saves", err)
		return SaveDeletePage{}, false
	}
	i := slices.IndexFunc(list.Saves, func(sv world.Save) bool { return sv.Name == name })
	if i < 0 || list.Newer {
		s.notFound(w, r, u)
		return SaveDeletePage{}, false
	}
	sv := list.Saves[i]
	row := SaveRow{Name: sv.Name, Size: uint64(sv.Size), Saved: sv.ModTime} //nolint:gosec // a file size is never negative
	if autosaveName.MatchString(sv.Name) {
		row.WorldName = list.WorldName
	}
	return SaveDeletePage{WorldID: id, WorldName: list.WorldName, Save: row, LoadsNext: list.LoadSave == sv.Name}, true
}

func (s *server) handleSaveDeleteForm(w http.ResponseWriter, r *http.Request, u store.User) {
	if p, ok := s.saveDeleteTarget(w, r, u); ok {
		s.page(w, r, http.StatusOK, u.Username, p)
	}
}

// runningSave says whether the world's game may be running and, if so,
// which save it loaded. Any state but stopped counts as running, so a
// game that is starting, stopping or cannot be asked keeps its save.
func (s *server) runningSave(id string) world.RunningSave {
	return func() (string, bool) {
		st := s.game.Status(id)
		if st.State == game.StateStopped {
			return "", false
		}
		return st.Save, true
	}
}

// handleSaveDelete deletes one save after the confirmation: a snapshot
// first, then the audit entry, then the file (SPEC 5.11, 6.2, 12.9).
func (s *server) handleSaveDelete(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	p, ok := s.saveDeleteTarget(w, r, u)
	if !ok {
		return
	}
	id, name := p.WorldID, p.Save.Name
	snap, err := s.worlds.DeleteSave(id, name, u.Username, s.runningSave(id), func() error {
		return s.addAudit(r.Context(), actor(u), AuditSaveDelete, id, name)
	})
	if err != nil {
		status, msg, ok := s.saveDeleteRefusal(w, r, u, err)
		if !ok {
			return
		}
		p.Error = i18n.M("worlds.saves.delete.nothing", "reason", msg)
		s.page(w, r, status, u.Username, p)
		return
	}
	s.runs.snapshotsChanged()
	q := url.Values{savesDeletedParam: {name}, savesUndoParam: {snap.Name}}
	http.Redirect(w, r, savesPath(id)+"?"+q.Encode(), http.StatusSeeOther)
}

// saveDeleteRefusal words a refused save delete; ok is false when the
// request was already answered.
func (s *server) saveDeleteRefusal(w http.ResponseWriter, r *http.Request, u store.User, err error) (int, i18n.Msg, bool) {
	switch {
	case errors.Is(err, world.ErrSaveInUse):
		return http.StatusConflict, i18n.M("worlds.saves.delete.in_use"), true
	case errors.Is(err, world.ErrSaveLoadUnknown):
		return http.StatusConflict, i18n.M("worlds.saves.delete.load_unknown"), true
	case errors.Is(err, world.ErrSaveWriting):
		return http.StatusConflict, i18n.M("worlds.saves.delete.writing"), true
	case errors.Is(err, world.ErrSaveNotFound):
		return http.StatusConflict, i18n.M("worlds.saves.gone"), true
	}
	return s.refusal(w, r, u, "delete save", err)
}

// deletedSaveToast says a save was deleted, with a link to the snapshot
// that holds it. It shows only when that snapshot is a save-delete
// snapshot of this world holding the file, and the file is gone, so no
// link can claim a delete that did not happen.
func (s *server) deletedSaveToast(id string, q url.Values, rows []SaveRow) []Toast {
	name, snapName := q.Get(savesDeletedParam), q.Get(savesUndoParam)
	if !world.ValidSaveName(name) || !world.ValidSnapshotName(snapName) ||
		slices.ContainsFunc(rows, func(row SaveRow) bool { return row.Name == name }) {
		return nil
	}
	snap, err := s.worlds.Snapshot(id, snapName)
	if err != nil || snap.Reason != world.ReasonSaveDelete ||
		!slices.ContainsFunc(snap.Files, func(f world.ManifestEntry) bool { return f.Path == world.SavesDir+"/"+name }) {
		return nil
	}
	link := i18n.LinkMsg{Href: snapshotsPath(id) + "?" + url.Values{"undo": {snapName}}.Encode(), Text: i18n.M("worlds.saves.deleted.link")}
	return []Toast{{Text: i18n.M("worlds.saves.deleted", "file", i18n.Code(name), "link", link), Drop: []string{savesDeletedParam, savesUndoParam}}}
}

// inUseSave is the save the world's running game loaded, whose row offers
// no Delete, or "" when no game runs or the save is not known.
func (s *server) inUseSave(id string) string {
	if loaded, running := s.runningSave(id)(); running {
		return loaded
	}
	return ""
}
