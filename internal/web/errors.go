package web

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// worldError turns an error from the world manager or an upload into a
// status and words for the admin that say what to do next. A 500 means the
// error is not the admin's to fix: the caller logs it and shows the plain
// error page, never these words. A 404 has no words either.
func worldError(err error) (int, i18n.Msg) {
	if ue, ok := errors.AsType[uploadError](err); ok {
		return http.StatusUnprocessableEntity, ue.msg
	}
	if ns, ok := errors.AsType[*world.NoSpaceError](err); ok {
		return http.StatusInsufficientStorage, i18n.M("worlds.error.nospace",
			"need", i18n.Size(ns.Need), "reserve", i18n.Size(ns.Reserve), "free", i18n.Size(ns.Free))
	}
	if de, ok := errors.AsType[*world.DamagedError](err); ok {
		return http.StatusConflict, damagedMsg(de)
	}
	if ue, ok := errors.AsType[*world.UnsupportedFileError](err); ok {
		return http.StatusConflict, i18n.M("worlds.error.unsupported_file", "path", ue.Path)
	}
	if ce, ok := errors.AsType[world.SaveClashError](err); ok {
		return http.StatusBadRequest, clashMsg(ce)
	}
	if le, ok := errors.AsType[world.UnpackLimitError](err); ok {
		return http.StatusUnprocessableEntity, i18n.M("worlds.upload.unpack_limit", "limit", i18n.Size(le.Limit))
	}
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, world.ErrNoSnapshot), errors.Is(err, world.ErrNotFolder),
		errors.Is(err, world.ErrNotDeleted):
		return http.StatusNotFound, i18n.Msg{}
	case errors.Is(err, world.ErrWorldChanged):
		return http.StatusConflict, i18n.M("worlds.error.world_changed")
	case errors.Is(err, world.ErrRestoreNameTaken):
		return http.StatusConflict, i18n.M("worlds.error.restore_name_taken")
	case errors.Is(err, world.ErrRestoreInterrupted):
		// SPEC 6.5: Foreman finishes an interrupted restore when it starts.
		return http.StatusConflict, i18n.M("worlds.error.restore_interrupted")
	case errors.Is(err, game.ErrFolderMissing):
		// SPEC 6.6: a folder moved aside is not a deleted world.
		return http.StatusConflict, i18n.M("worlds.error.folder_missing")
	case errors.Is(err, world.ErrBusy):
		return http.StatusConflict, msgBusy()
	case errors.Is(err, world.ErrNewerFormat):
		return http.StatusConflict, i18n.M("worlds.error.newer_format")
	case errors.Is(err, world.ErrActive):
		return http.StatusConflict, i18n.M("worlds.error.active")
	case errors.Is(err, world.ErrArchiveActive):
		return http.StatusConflict, i18n.M("worlds.error.archive_active")
	case errors.Is(err, world.ErrSaveExists):
		return http.StatusConflict, i18n.M("worlds.error.save_exists")
	case errors.Is(err, world.ErrUnreadable):
		return http.StatusConflict, i18n.M("worlds.error.unreadable")
	case errors.Is(err, world.ErrNotZip):
		return http.StatusUnprocessableEntity, i18n.M("worlds.upload.not_zip")
	case errors.Is(err, world.ErrUnsafeEntry):
		return http.StatusUnprocessableEntity, i18n.M("worlds.upload.unsafe_entry")
	case errors.Is(err, world.ErrTooManyEntries):
		return http.StatusUnprocessableEntity, i18n.M("worlds.upload.too_many_entries")
	case errors.Is(err, world.ErrSaveName):
		return http.StatusUnprocessableEntity, i18n.M("worlds.error.save_name")
	case errors.Is(err, world.ErrSaveNotFound):
		return http.StatusUnprocessableEntity, i18n.M("worlds.error.save_not_found")
	case errors.Is(err, world.ErrNameEmpty):
		return http.StatusBadRequest, i18n.M("worlds.error.name_empty")
	case errors.Is(err, world.ErrNameTaken):
		return http.StatusBadRequest, i18n.M("worlds.error.name_taken")
	case errors.Is(err, world.ErrNameBad):
		return http.StatusBadRequest, i18n.M("worlds.error.name_bad", "count", world.MaxWorldName)
	case errors.Is(err, world.ErrBadGameVersion):
		return http.StatusBadRequest, msgBadGameVersion()
	case errors.Is(err, world.ErrNoFolder):
		return http.StatusBadRequest, msgNoFolder()
	case errors.Is(err, world.ErrNoSaves):
		return http.StatusBadRequest, msgNoSaves()
	case errors.Is(err, world.ErrWrongName):
		return http.StatusBadRequest, i18n.M("worlds.error.wrong_name")
	case errors.Is(err, world.ErrCloneNoSave):
		return http.StatusBadRequest, i18n.M("worlds.clone.error.no_save")
	case errors.Is(err, world.ErrSpaceAgeOld):
		return http.StatusBadRequest, msgSpaceAgeOld()
	case errors.Is(err, world.ErrBadPreset):
		return http.StatusBadRequest, i18n.M("worlds.generate.error.preset")
	}
	return http.StatusInternalServerError, i18n.Msg{}
}

// The messages more than one place shows. Each is a function so a caller
// cannot change a shared value.
func msgBusy() i18n.Msg             { return i18n.M("worlds.error.busy") }
func msgOperationRunning() i18n.Msg { return i18n.M("worlds.error.operation_running") }
func msgBadGameVersion() i18n.Msg   { return i18n.M("worlds.error.bad_game_version") }
func msgNoFolder() i18n.Msg         { return i18n.M("worlds.error.no_folder") }
func msgNoSaves() i18n.Msg          { return i18n.M("worlds.error.no_saves") }
func msgSpaceAgeOld() i18n.Msg      { return i18n.M("worlds.error.space_age_old") }
func msgNameEmpty() i18n.Msg        { return i18n.M("worlds.error.name_empty") }

func clashMsg(e world.SaveClashError) i18n.Msg {
	return i18n.M("worlds.error.save_clash", "name", e.Name)
}

func damagedMsg(e *world.DamagedError) i18n.Msg {
	switch e.Kind {
	case world.DamageBadPath:
		return i18n.M("worlds.error.damaged.bad_path", "path", e.Path)
	case world.DamageMissing:
		return i18n.M("worlds.error.damaged.missing", "path", e.Path)
	case world.DamageChangedSince:
		return i18n.M("worlds.error.damaged.changed_since", "path", e.Path)
	}
	return i18n.M("worlds.error.damaged.changed", "path", e.Path)
}

// refusal maps err with worldError. When err has no words for the page it
// answers the request itself, 404 or 500, and returns ok false.
func (s *server) refusal(w http.ResponseWriter, r *http.Request, u store.User, what string, err error) (status int, msg i18n.Msg, ok bool) {
	return s.refusalBy(worldError, w, r, u, what, err)
}

// refusalBy is refusal with the mapper that words err.
func (s *server) refusalBy(words func(error) (int, i18n.Msg), w http.ResponseWriter, r *http.Request, u store.User, what string, err error) (status int, msg i18n.Msg, ok bool) {
	status, msg = words(err)
	switch status {
	case http.StatusNotFound:
		s.notFound(w, r, u)
		return 0, i18n.Msg{}, false
	case http.StatusInternalServerError:
		s.fail(w, r, what, err)
		return 0, i18n.Msg{}, false
	}
	return status, msg, true
}

// notFoundOrFail answers an error that stops a page from being shown at
// all: 404 when the thing asked for is not there, otherwise 500.
func (s *server) notFoundOrFail(w http.ResponseWriter, r *http.Request, u store.User, what string, err error) {
	if status, _ := worldError(err); status == http.StatusNotFound {
		s.notFound(w, r, u)
		return
	}
	s.fail(w, r, what, err)
}

// ErrorPage is a whole-page error for 403, 404, 500 and any other status.
// Detail, when set, replaces the default explanation for the status; it
// must never contain a secret or an internal error string.
type ErrorPage struct {
	Status int
	Detail i18n.Msg
	// Title, when set, replaces the status's heading.
	Title i18n.Msg
	// ActionPath, when set, adds a primary button with ActionLabel before
	// the link home: the likely next step.
	ActionLabel i18n.Msg
	ActionPath  string
	// Area is the top bar's link for the area the address falls under, and
	// AreaTabs that area's tabs ("settings" or "worlds"), with SettingsTab
	// the settings tab marked current. Render fills them from the address,
	// so an error keeps its area (DESIGN 6, "Sub-navigation").
	Area        string
	AreaTabs    string
	SettingsTab string
}

func (p ErrorPage) navItem() string { return p.Area }

// errorArea is the area an address falls under, for its error page.
func errorArea(path string, p ErrorPage) ErrorPage {
	under := func(prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
	switch {
	case strings.HasPrefix(path, "/settings/"):
		p.Area, p.AreaTabs = generalPath(), "settings"
		// The tabs that have a page under them mark it as current but not the page.
		for prefix, tab := range map[string]string{generalPath(): "general-confirm", PathNotifications: "notification", usersPath(): "user", PathAPITokens: "api-token"} {
			if under(prefix) {
				p.SettingsTab = tab
			}
		}
	case under("/worlds"), under(PathFavorites), under(PathDeleted), under(PathGenerate), under(PathImport):
		p.Area, p.AreaTabs = PathWorlds, "worlds"
	case under(PathSnapshots):
		p.Area = PathSnapshots
	case under(PathConsole), under(PathChat):
		p.Area = PathServer
	}
	return p
}

func (ErrorPage) templateName() string { return "error" }

// Heading is the page's h1 and title for its status.
func (p ErrorPage) Heading() i18n.Msg {
	if !p.Title.IsZero() {
		return p.Title
	}
	switch p.Status {
	case http.StatusForbidden:
		return i18n.M("common.error.forbidden.heading")
	case http.StatusNotFound:
		return i18n.M("common.error.notfound.heading")
	case http.StatusInternalServerError:
		return i18n.M("common.error.internal.heading")
	default:
		return i18n.M("common.error.other.heading")
	}
}

// Explanation says what happened and what to do next (DESIGN 9).
func (p ErrorPage) Explanation() i18n.Msg {
	if !p.Detail.IsZero() {
		return p.Detail
	}
	switch p.Status {
	case http.StatusForbidden:
		return i18n.M("common.error.forbidden.text")
	case http.StatusNotFound:
		return i18n.M("common.error.notfound.text")
	case http.StatusInternalServerError:
		return i18n.M("common.error.internal.text")
	default:
		return i18n.M("common.error.other.text")
	}
}
