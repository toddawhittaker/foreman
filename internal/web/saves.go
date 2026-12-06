package web

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Routes of the saves screens (SPEC 5.11). A world's own page is
// /worlds/{id}.
const (
	patternSaves    = "/worlds/{id}/saves"
	patternSave     = "/worlds/{id}/saves/{name}"
	patternLoadSave = "/worlds/{id}/load-save"
)

// Names of the form fields: the file on the upload form and the button a
// row of the saves table submits.
const (
	saveUploadField = "save"
	saveLoadField   = "load"
)

// loadErrorID is the id of the load choice's error, where the error summary
// sends focus (DESIGN 7.2).
const loadErrorID = "load-save-error"

func (s *server) saveRoutes() {
	s.mux.HandleFunc("GET "+patternSaves, s.requireUser(s.handleSaves))
	s.handleUpload("POST "+patternSaves, withFraming(s.saveUploadLimit), s.requireUser(s.guardUpload(s.handleSaveUpload)))
	s.handleLong("GET "+patternSave, s.requireUser(s.handleSaveDownload))
	s.mux.HandleFunc("POST "+patternLoadSave, s.requireUser(s.handleLoadSave))
	s.saveDeleteRoutes()
}

// SaveRow is one row of the saves table.
type SaveRow struct {
	Name  string
	Href  string
	Size  uint64
	Saved time.Time
	// WorldName is set on an autosave: the row reads "<world>, <time>" and
	// the file name is secondary text (SPEC 5.11).
	WorldName string
	Loads     bool // the save the game loads next
	// LoadValue is what the row's "Load next" button posts: the save's name,
	// or empty on the newest row, so later autosaves still win (SPEC 7.11).
	LoadValue string
	// DeleteHref is the row's delete confirmation, "" for the save the
	// running game loaded and while no save can be deleted (SPEC 5.11).
	DeleteHref string
}

// ButtonID is the row's "Load next" button id: a hash of the save's file
// name, which may hold spaces and other characters an id should not. Keyed
// to the save, not the row, so a save added meanwhile does not hand the id
// to another row, and htmx's same-id focus return finds the save that was
// pressed (Epic 13, ruling 9).
func (r SaveRow) ButtonID() string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(r.Name))
	return fmt.Sprintf("load-next-%016x", h.Sum64())
}

// SavesPage is a world's saves (SPEC 5.11, DESIGN 8.3).
type SavesPage struct {
	// UploadLimit is the save upload limit in bytes, which the drop zone shows.
	UploadLimit uint64
	WorldName   string
	// Active marks the active world in the heading, as on its Overview.
	Active    bool
	WorldHref string
	SavesHref string
	LoadHref  string
	// Newer is true when a newer Foreman wrote the world: the saves can be
	// downloaded but nothing can be changed.
	Newer bool
	Rows  []SaveRow
	// OlderHref is set when more saves exist than the table shows.
	OlderHref string
	// LoadSave is the chosen save's name, empty for the newest.
	LoadSave string
	// LoadMissing is true when the chosen save is no longer in the folder.
	LoadMissing bool
	// DeleteBlocked is true while a game runs whose loaded save Foreman
	// cannot tell: any delete would be refused, so no row offers one.
	DeleteBlocked bool
	// Uploaded and Chosen report what the last request did; Deleted is the
	// toast after a save was deleted.
	Uploaded string
	Chosen   bool
	Deleted  []Toast

	UploadError i18n.Msg
	LoadError   i18n.Msg
}

// UploadZone is the upload form's save field (DESIGN 7.10).
func (p SavesPage) UploadZone() DropZone {
	return DropZone{ID: "save-file", Name: saveUploadField, Label: i18n.M("worlds.saves.upload.label"),
		Accept: ".zip", MaxBytes: p.UploadLimit, Error: p.UploadError}
}

func (SavesPage) templateName() string { return "saves" }
func (SavesPage) navItem() string      { return PathWorlds }

// Tabs links the world's pages; a world a newer Foreman wrote has no
// settings to show (DESIGN 6).
func (p SavesPage) Tabs() WorldTabs {
	return WorldTabs{Path: p.WorldHref, Current: "saves", Settings: !p.Newer}
}

func (p SavesPage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists the form errors in the order the forms appear.
func (p SavesPage) Problems() []Problem {
	return problems(
		Problem{"save-file", p.UploadError},
		Problem{loadErrorID, p.LoadError},
	)
}

// autosaveName matches the files the game cycles through, _autosave1.zip
// and on.
var autosaveName = regexp.MustCompile(`^_autosave[0-9]+\.zip$`)

// downloadTimeLayout is the save time in a download's name, in UTC, the one
// zone the server knows; the suffix says so.
const downloadTimeLayout = "2006-01-02-15-04-05UTC"

// saveHref is a save's download, built from the pattern its handler is
// registered on, as worldURL builds the others.
func saveHref(id, name string) string {
	return strings.Replace(worldURL(patternSave, url.PathEscape(id)), "{name}", url.PathEscape(name), 1)
}

// loadSavePath is where choosing the save that loads next posts.
func loadSavePath(id string) string { return worldURL(patternLoadSave, id) }

// buildSavesPage reads a world and lays out its page. all shows every save
// instead of the newest maxListRows.
func (s *server) buildSavesPage(id string, all bool) (SavesPage, error) {
	inUse, running := s.runningSave(id)()
	list, err := s.worlds.Saves(id)
	if err != nil {
		return SavesPage{}, err
	}
	p := SavesPage{
		DeleteBlocked: running && inUse == "" && !list.Newer,
		WorldName:     list.WorldName,
		WorldHref:     worldPath(id),
		SavesHref:     savesPath(id),
		LoadHref:      loadSavePath(id),
		Newer:         list.Newer,
		LoadSave:      list.LoadSave,
	}
	chosen := chosenIndex(list)
	p.LoadMissing = list.LoadSave != "" && chosen < 0
	// The save that loads next: the chosen one, else the newest.
	loads := max(chosen, 0)
	shown := list.Saves
	if !all && len(shown) > maxListRows {
		shown = shown[:maxListRows]
		p.OlderHref = p.SavesHref + "?all=1"
	}
	for i, sv := range shown {
		row := SaveRow{
			Name:  sv.Name,
			Href:  saveHref(id, sv.Name),
			Size:  uint64(sv.Size), //nolint:gosec // a file size is never negative
			Saved: sv.ModTime,
			Loads: i == loads,
		}
		if autosaveName.MatchString(sv.Name) {
			row.WorldName = list.WorldName
		}
		if i > 0 {
			row.LoadValue = sv.Name
		}
		if !list.Newer && (!running || (inUse != "" && sv.Name != inUse)) {
			row.DeleteHref = saveDeletePath(id, sv.Name)
		}
		p.Rows = append(p.Rows, row)
	}
	return p, nil
}

// chosenIndex is the place of the chosen save in the list, or -1 when none
// is chosen or the chosen file is gone.
func chosenIndex(list world.SaveList) int {
	return slices.IndexFunc(list.Saves, func(sv world.Save) bool { return sv.Name == list.LoadSave })
}

// loadsNext is the name of the save the game loads at its next start when
// that is not the newest, or "" when the newest loads: no choice is set,
// the newest is chosen, or the chosen file is gone (SPEC 7.11, 17.7).
func (s *server) loadsNext(id string) string {
	if s.worlds.LoadChoice(id) == "" {
		return ""
	}
	list, err := s.worlds.Saves(id)
	if err != nil {
		return ""
	}
	if i := chosenIndex(list); i > 0 {
		return list.Saves[i].Name
	}
	return ""
}

// showSaves renders a world's saves page. edit adds what the request did.
func (s *server) showSaves(w http.ResponseWriter, r *http.Request, u store.User, status int, edit func(*SavesPage)) {
	p, err := s.buildSavesPage(r.PathValue("id"), r.URL.Query().Get("all") != "")
	if err != nil {
		s.notFoundOrFail(w, r, u, "list saves", err)
		return
	}
	if sum, err := s.worlds.Get(r.Context(), r.PathValue("id")); err == nil {
		p.Active = sum.Active
	}
	p.UploadLimit = zoneLimit(s.saveUploadLimit(r.Context()))
	if edit != nil {
		edit(&p)
	}
	s.page(w, r, status, u.Username, p)
}

// handleSaves lists a world's saves (SPEC 5.11).
func (s *server) handleSaves(w http.ResponseWriter, r *http.Request, u store.User) {
	s.showSaves(w, r, u, http.StatusOK, func(p *SavesPage) {
		q := r.URL.Query()
		if name := q.Get("uploaded"); slices.ContainsFunc(p.Rows, func(row SaveRow) bool { return row.Name == name }) {
			p.Uploaded = name
		}
		p.Chosen = q.Get("chosen") != ""
		p.Deleted = s.deletedSaveToast(r.PathValue("id"), q, p.Rows)
	})
}

// handleSaveUpload adds an uploaded save to a world (SPEC 5.11). It never
// replaces a save that has the name.
func (s *server) handleSaveUpload(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	refuse := func(err error) {
		status, msg, ok := s.refusal(w, r, u, "upload save", err)
		if ok {
			s.showSaves(w, r, u, status, func(p *SavesPage) { p.UploadError = msg })
		}
	}

	if err := s.worlds.FolderThere(id); err != nil {
		s.notFoundOrFail(w, r, u, "open world", err)
		return
	}
	if list, err := s.worlds.Saves(id); err == nil && list.Newer {
		refuse(world.ErrNewerFormat)
		return
	}

	create := func() (*os.File, string, error) { return s.worlds.CreateSaveTemp(id) }
	remove := func(temp string) error { return s.worlds.RemoveSaveTemp(id, temp) }
	up, err := receiveInto(r, create, remove, saveUploadField, s.worlds.Dirs().Worlds, s.saveUploadLimit(r.Context()), nil)
	if err != nil {
		refuse(err)
		return
	}
	// AddSave checks the name and the zip, and removes the temp file
	// whatever happens (SPEC 14.5, 14.6).
	if err := s.worlds.AddSave(id, up.FileName, up.Temp); err != nil {
		refuse(err)
		return
	}
	http.Redirect(w, r, savesPath(id)+"?uploaded="+url.QueryEscape(up.FileName), http.StatusSeeOther)
}

// handleSaveDownload sends a save as a file, with the read and write
// deadlines already lifted by the route (SPEC 5.11).
func (s *server) handleSaveDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	f, info, err := s.worlds.OpenSave(r.PathValue("id"), r.PathValue("name"))
	if errors.Is(err, world.ErrSaveNotFound) {
		err = fs.ErrNotExist
	}
	if err != nil {
		s.notFoundOrFail(w, r, u, "open save", err)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", s.saveDisposition(r, info))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// saveDisposition names a download. An autosave takes the world's name and
// its save time, so it is not just _autosave3.zip; the world's name is user
// text, which downloadStem and attachment make safe for a header. Any
// other save keeps its own name, and so does an autosave when the world's
// name cannot be read.
func (s *server) saveDisposition(r *http.Request, info fs.FileInfo) string {
	plain := mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()})
	if !autosaveName.MatchString(info.Name()) {
		return plain
	}
	sum, err := s.worlds.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return plain
	}
	return attachment(downloadStem(sum.Name, info.ModTime().UTC().Format(downloadTimeLayout), "") + ".zip")
}

// handleLoadSave sets which save the game loads: a named one, or the
// newest (SPEC 7.11). It changes only world.json.
func (s *server) handleLoadSave(w http.ResponseWriter, r *http.Request, u store.User) {
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	choice, sent := r.PostForm[saveLoadField]
	if !sent {
		s.showSaves(w, r, u, http.StatusUnprocessableEntity, func(p *SavesPage) { p.LoadError = i18n.M("worlds.saves.choose") })
		return
	}
	if err := s.worlds.SetLoadSave(id, choice[0]); err != nil {
		status, msg, ok := s.refusal(w, r, u, "choose save", err)
		if !ok {
			return
		}
		if errors.Is(err, world.ErrSaveNotFound) {
			msg = i18n.M("worlds.saves.gone")
		}
		s.showSaves(w, r, u, status, func(p *SavesPage) { p.LoadError = msg })
		return
	}
	http.Redirect(w, r, savesPath(id)+"?chosen=1", http.StatusSeeOther)
}
