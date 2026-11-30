package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Settings routes (SPEC 11, DESIGN 8.10).
const (
	PathSettings        = "/worlds/{id}/settings"
	PathSettingsRaw     = "/worlds/{id}/settings/raw/{file}"
	PathSettingsConfirm = "/worlds/{id}/settings/confirm"
)

// rawBodyLimit is the largest raw-editor post: the 1 MB the text may hold,
// at its largest when percent-encoded, plus the other fields.
const rawBodyLimit = 4 << 20

// hostOSTimeout is how long the form waits for Docker to name its system.
const hostOSTimeout = 3 * time.Second

func settingsPath(id string) string        { return worldPath(id) + "/settings" }
func settingsConfirmPath(id string) string { return settingsPath(id) + "/confirm" }
func settingsRawPath(id, file string) string {
	return settingsPath(id) + "/raw/" + file
}

// ActiveSettingsPath is the settings page of the world the Server page is
// about (DESIGN 8.10).
func (p ServerPage) ActiveSettingsPath() string { return p.ActivePath() + "/settings" }

type settingsHandlers struct {
	s       *server
	pending *pendingStore
}

func (s *server) settingsRoutes() {
	h := &settingsHandlers{s: s, pending: newPendingStore(s.now)}
	s.settings = h
	s.mux.HandleFunc("GET "+PathSettings, s.requireUser(h.handleForm))
	s.mux.HandleFunc("POST "+PathSettings, s.requireUser(h.handlePreview))
	s.mux.HandleFunc("GET "+PathSettingsRaw, s.requireUser(h.handleRawForm))
	s.handleUpload("POST "+PathSettingsRaw, fixedLimit(rawBodyLimit), s.requireUser(h.handleRawPreview))
	// A running game saves before its snapshot (SPEC 6.10), which can outlast
	// the usual deadlines.
	s.handleLong("POST "+PathSettingsConfirm, s.requireUser(h.handleConfirm))
	s.mux.HandleFunc("POST "+PathSettingsWhitelist, s.requireUser(h.handleWhitelistSwitch))
}

// settingsWorld is a world and its settings files as they are on disk now.
type settingsWorld struct {
	sum  world.Summary
	line string
	// cfg and adminCfg are server-settings.json and server-adminlist.json.
	cfg, adminCfg world.ConfigRead
	admins        []string
	adminsBroken  bool
	running       bool
	// hostOS is the system Docker reported for the game's host; "" when it
	// did not say or was not asked. osAsked is true once it was asked.
	hostOS  string
	osAsked bool
	lists   settingsLists
	// readOnly says why the world cannot be changed; zero when it can.
	readOnly i18n.Msg
}

// text is server-settings.json as the form reads it: a missing file is an
// empty object.
func (w settingsWorld) text() []byte {
	if !w.cfg.Found {
		return []byte("{}")
	}
	return w.cfg.Data
}

// formText is the text the form reads. A world with no file starts with its
// own name as the server name, auto-pause on and Foreman's autosave slots, so
// a first save has all three (SPEC 11.1).
func (w settingsWorld) formText() []byte {
	if w.cfg.Found {
		return w.cfg.Data
	}
	return append(append([]byte(`{"name": `), jsonString(w.sum.Name)...),
		fmt.Sprintf(`, "auto_pause": true, "autosave_slots": %d}`, gamesettings.ForemanAutosaveSlots)...)
}

// caps says which fields the world's form offers (SPEC 11.1).
func (w settingsWorld) caps() formCaps {
	return formCaps{PauseOnJoin: gamesettings.HasPauseWhenConnect(w.line), Fork: !w.forkOff()}
}

// forkOff is true when Docker reported a host that is not Linux. An answer
// that did not come leaves the field on, since the game image is Linux-only.
func (w settingsWorld) forkOff() bool { return w.hostOS != "" && w.hostOS != "linux" }

// load finds the world named in the path and reads its two settings files.
// It answers the request itself and returns false when it cannot.
func (h *settingsHandlers) load(w http.ResponseWriter, r *http.Request, u store.User) (settingsWorld, bool) {
	sum, ok := h.s.findWorld(w, r, u)
	if !ok {
		return settingsWorld{}, false
	}
	sw, err := h.loadWorld(r.Context(), sum)
	if err != nil {
		h.s.notFoundOrFail(w, r, u, "read settings", err)
		return settingsWorld{}, false
	}
	return sw, true
}

// loadWorld reads a world's settings files and player lists as they are now.
func (h *settingsHandlers) loadWorld(ctx context.Context, sum world.Summary) (settingsWorld, error) {
	s := h.s
	sw := settingsWorld{sum: sum}
	sw.line, _ = mapgen.Line(sum.GameVersion)
	var err error
	if sw.cfg, err = s.worlds.ReadConfig(sum.ID, world.ServerSettingsFile); err != nil {
		return settingsWorld{}, fmt.Errorf("read server settings: %w", err)
	}
	if sw.adminCfg, err = s.worlds.ReadConfig(sum.ID, world.ServerAdminListFile); err != nil {
		return settingsWorld{}, fmt.Errorf("read admin list: %w", err)
	}
	if sw.adminCfg.Found {
		if sw.admins, err = gamesettings.ParseAdminList(sw.adminCfg.Data); err != nil {
			sw.admins, sw.adminsBroken = nil, true
		}
	}
	restarting := false
	if s.game != nil {
		// A crashed or crash-looping game follows its container: with none
		// up the files are edited; with one up no game takes a change and a
		// file written now may be one the game keeps (SPEC 7.6, 8.3, 8.9, 11).
		state := s.game.Status(sum.ID).State
		sw.running = game.EditsGoLive(state)
		restarting = game.CrashedContainerUp(state, s.game.ContainerUp(sum.ID))
	}
	if sw.lists, err = h.loadLists(ctx, sum, sw.running); err != nil {
		return settingsWorld{}, fmt.Errorf("read player lists: %w", err)
	}
	switch {
	case sum.Newer:
		sw.readOnly = i18n.M("worlds.error.newer_format")
	case sum.Unreadable:
		sw.readOnly = i18n.M("settings.readonly.unreadable")
	case restarting:
		sw.readOnly = i18n.M("settings.readonly.restarting")
	}
	return sw, nil
}

// askOS asks Docker which system the game runs on, once. The answer stays ""
// when there is no server control, the daemon does not say or it does not
// answer in time.
func (h *settingsHandlers) askOS(ctx context.Context, sw *settingsWorld) {
	if sw.osAsked || h.s.game == nil {
		return
	}
	sw.osAsked = true
	ctx, cancel := context.WithTimeout(ctx, hostOSTimeout)
	defer cancel()
	if os, err := h.s.game.HostOS(ctx); err == nil {
		sw.hostOS = strings.ToLower(strings.TrimSpace(os))
	}
}

// formPage fills the form page for a world. Only a page that draws the form
// asks Docker for its system, to show fork saving as on or disabled.
func (h *settingsHandlers) formPage(ctx context.Context, sw settingsWorld, text []byte, names []string) SettingsPage {
	h.askOS(ctx, &sw)
	return sw.formPage(text, names)
}

// formPage fills the form from the settings text and admin names given.
func (sw settingsWorld) formPage(text []byte, names []string) SettingsPage {
	p := SettingsPage{
		WorldID: sw.sum.ID, WorldName: sw.sum.Name, Active: sw.sum.Active, ReadOnly: sw.readOnly,
		Running: sw.running, AdminsBroken: sw.adminsBroken, ShowAll: true,
		Admins:         strings.Join(names, "\n"),
		HasPauseOnJoin: sw.caps().PauseOnJoin, ForkOff: sw.forkOff(), HostOS: sw.hostOS,
	}
	sw.lists.fill(&p)
	cur, ok := readServerValues(text)
	if !ok {
		p.Broken = true
		return p
	}
	p.Name, p.Description = cur.Name, cur.Description
	p.Visibility = string(cur.Visibility)
	switch cur.Visibility {
	case "":
		// The game needs a visibility, so the form saves one (SPEC 11.2).
		p.Visibility = string(gamesettings.VisibilityHidden)
		p.VisibilityHint = i18n.M("settings.visibility.unset")
	case gamesettings.VisibilityPublic:
		p.Visibility = ""
		p.VisibilityHint = i18n.M("settings.visibility.public")
	}
	p.PasswordSet = cur.PasswordSet
	p.MaxPlayers, p.Interval, p.Slots = cur.MaxPlayers, cur.Interval, cur.Slots
	p.AFK, p.Upload, p.UploadSlots = cur.AFK, cur.Upload, cur.UploadSlots
	p.Verify, p.IgnoreLimit, p.AutoPause, p.PauseOnJoin = cur.Verify, cur.IgnoreLimit, cur.AutoPause, cur.PauseOnJoin
	p.OnlyAdminsPause, p.NonBlocking, p.Commands = cur.OnlyAdminsPause, cur.NonBlocking, cur.Commands
	return p
}

// fromEdit returns the texts of the previewed change under token, for a form
// refilled after "Go back and edit".
func (h *settingsHandlers) fromEdit(token string, u store.User, id string, raw bool) (*pendingChange, bool) {
	c, ok := h.pending.get(token, u.ID, id)
	if !ok || c.Raw != raw {
		return nil, false
	}
	return c, true
}

func (c *pendingChange) file(name string) (pendingFile, bool) {
	for _, f := range c.Files {
		if f.File == name {
			return f, true
		}
	}
	return pendingFile{}, false
}

// fileNames lists the files of a change, for the audit entry and the log.
func fileNames(files []pendingFile) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.File
	}
	return names
}

func (h *settingsHandlers) handleForm(w http.ResponseWriter, r *http.Request, u store.User) {
	sw, ok := h.load(w, r, u)
	if !ok {
		return
	}
	text, names, edit := sw.formText(), sw.admins, ""
	c, fromEdit := h.fromEdit(r.URL.Query().Get("edit"), u, sw.sum.ID, false)
	if fromEdit {
		edit = r.URL.Query().Get("edit")
		if f, ok := c.file(world.ServerSettingsFile); ok {
			text = f.New
		}
		if f, ok := c.file(world.ServerAdminListFile); ok {
			if n, err := gamesettings.ParseAdminList(f.New); err == nil {
				names = n
			}
		}
	}
	p := h.formPage(r.Context(), sw, text, names)
	if fromEdit {
		refillLists(&p, c)
	}
	p.Edit = edit
	p.ShowAll = false
	p.Section = settingsSection(r.URL.Query().Get(sectionQuery))
	if fromEdit && c.Section != "" && r.URL.Query().Get(sectionQuery) == "" {
		p.Section = c.Section
	}
	p.Connected = h.connected(r.Context(), sw, p.Admins)
	p.PasswordPending = p.PasswordSet && !bytes.Equal(carriedPassword(sw.formText()), carriedPassword(text))
	h.fillDone(&p, sw, r)
	p.Player = h.s.playerResults.take(u.ID, sw.sum.ID, settingsPath(sw.sum.ID))
	if p.Player != nil {
		p.Section = playerSection(p.Player.Action)
	}
	if r.URL.Query().Get(switchQuery) != "" {
		p.Section = "whitelist"
	}
	h.s.page(w, r, http.StatusOK, u.Username, p)
}

// connected lists who is in the running game and could be made an admin, for
// the form (SPEC 11.1, 8.1). It is empty when the game is not running, when
// nobody is on, and when the game cannot say.
func (h *settingsHandlers) connected(ctx context.Context, sw settingsWorld, adminsText string) []string {
	if h.s.game == nil || !sw.running || sw.adminsBroken || !sw.readOnly.IsZero() {
		return nil
	}
	return connected(h.s.online(ctx, sw.sum.ID).Names, adminsText)
}

// fillDone shows the result of the save the browser was sent back from. The
// link names a snapshot of this world taken for a settings change, so a
// crafted link cannot put other words on the page.
func (h *settingsHandlers) fillDone(p *SettingsPage, sw settingsWorld, r *http.Request) {
	q := r.URL.Query()
	if fillSwitchDone(p, sw, q.Get(switchQuery)) {
		return
	}
	if q.Get("saved") != "1" {
		return
	}
	if name := q.Get("snap"); name != "" {
		sn, err := h.s.worlds.Snapshot(sw.sum.ID, name)
		if err != nil || sn.Reason != world.ReasonSettings {
			return
		}
		p.Done, p.DoneSnap = i18n.M("settings.done.saved", "label", snapshotLabelArg(sn)), sn.Name
	} else {
		p.Done = i18n.M("settings.done.saved_plain")
	}
	p.DoneRestart = sw.running && q.Get("restart") == "1"
}

// handlePreview turns the posted form into a pending change and shows its
// diff (SPEC 11.3).
func (h *settingsHandlers) handlePreview(w http.ResponseWriter, r *http.Request, u store.User) {
	s := h.s
	sw, ok := h.load(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	// The sub-page the form was posted from, kept on every page this answers with.
	var section string
	if v := r.PostFormValue(sectionQuery); v != "" {
		section = settingsSection(v)
	}
	if !sw.readOnly.IsZero() {
		p := h.formPage(r.Context(), sw, sw.formText(), sw.admins)
		p.Error, p.Section = sw.readOnly, section
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	text := sw.formText()
	_, readable := readServerValues(text)
	if !readable {
		p := h.formPage(r.Context(), sw, text, sw.admins)
		p.Section = section
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	var carried []byte
	edit := r.PostFormValue("edit")
	if c, ok := h.fromEdit(edit, u, sw.sum.ID, false); ok {
		if f, ok := c.file(world.ServerSettingsFile); ok {
			carried = carriedPassword(f.New)
		}
	} else {
		edit = ""
	}
	edit2, files, errs, err := h.formChange(r.Context(), &sw, r.PostForm, carried)
	if err != nil {
		s.fail(w, r, "apply settings form", err)
		return
	}
	in := edit2.In
	if errs.has() {
		p := h.formPage(r.Context(), sw, text, sw.admins)
		p.setPosted(in)
		p.Admins, p.Edit, p.formErrors, p.Section = in.Admins, edit, errs, section
		p.Bans, p.Whitelist = in.Bans, in.Whitelist
		p.Connected = h.connected(r.Context(), sw, in.Admins)
		p.PasswordDropped = in.Password != ""
		if v := gamesettings.Visibility(in.Visibility); slices.Contains(gamesettings.FormVisibilities, v) {
			p.Visibility = in.Visibility
		}
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	h.showPreview(w, r, u, sw, pendingChange{UserID: u.ID, WorldID: sw.sum.ID, Form: &edit2, Files: files, Section: section}, false)
}

// formChange turns a posted settings form into the files it changes,
// applied to the files as they are now (SPEC 11.3). carried is the game
// password of an earlier, previewed edit. It may ask Docker for its system,
// which it notes in sw.
func (h *settingsHandlers) formChange(ctx context.Context, sw *settingsWorld, form url.Values, carried []byte) (formEdit, []pendingFile, formErrors, error) {
	text := sw.formText()
	in := readPostedForm(form.Get, func(k string) bool { _, ok := form[k]; return ok })
	if !sw.adminsBroken {
		in.addMadeAdmin()
	}
	var names []string
	var adminErr i18n.Msg
	if in.AdminsPosted && !sw.adminsBroken {
		var bad int
		if names, bad = adminLines(in.Admins); bad > 0 {
			adminErr = i18n.M("settings.admins.bad_name", "line", bad, "max", gamesettings.MaxNameBytes)
		}
	}
	// Only a changed fork saving needs to know Docker's system: the setting is
	// refused off Linux.
	if cur, _ := readServerValues(text); in.NonBlocking != cur.NonBlocking {
		h.askOS(ctx, sw)
	}
	edit := formEdit{BaseText: text, BaseAdmins: sw.admins, In: in, Caps: sw.caps(), Carried: carried, Names: names}
	edit.Bans = postedList(in.Bans, in.BansPosted && sw.lists.bansEditable(), sw.lists.banNames())
	edit.Whitelist = postedList(in.Whitelist, in.WhitelistPosted && sw.lists.whitelistEditable(), sw.lists.whitelist)
	files, errs, err := buildFiles(*sw, edit)
	if err != nil {
		return formEdit{}, nil, formErrors{}, err
	}
	if !adminErr.IsZero() {
		errs.AdminsError = adminErr
	}
	errs.BansError, errs.WhitelistError = edit.Bans.err, edit.Whitelist.err
	return edit, files, errs, nil
}

// formEdit is what a form submission asked for, kept with its pending change
// so the change can be applied again to files that moved before it was
// confirmed, without undoing what moved them.
type formEdit struct {
	// BaseText and BaseAdmins are the files as the form showed them.
	BaseText   []byte
	BaseAdmins []string
	In         postedForm
	// Caps are the fields the form offered, kept so a change applied again
	// after the files moved offers the same ones.
	Caps    formCaps
	Carried []byte
	// Names are the admins as posted; used only when In.AdminsPosted.
	Names []string
	// Bans and Whitelist are the lists' boxes as posted.
	Bans, Whitelist listEdit
}

// buildFiles works out the files a form edit changes, applied to the files as
// they are now: only fields the person changed from what the form showed are
// written, and only admins they added or removed.
func buildFiles(sw settingsWorld, e formEdit) ([]pendingFile, formErrors, error) {
	shown, ok := readServerValues(e.BaseText)
	if !ok {
		return nil, formErrors{}, errors.New("server-settings.json is not an object")
	}
	text := sw.formText()
	next, errs, err := applyForm(text, shown, e.In, e.Carried, e.Caps)
	if err != nil || errs.has() {
		return nil, errs, err
	}
	var files []pendingFile
	if len(gamesettings.Diff(sw.cfg.Data, next)) > 0 {
		files = append(files, pendingFile{File: world.ServerSettingsFile, Hash: sw.cfg.Hash, New: next})
	}
	if e.In.AdminsPosted && !sw.adminsBroken {
		promote, demote := gamesettings.AdminDiff(e.BaseAdmins, e.Names)
		target := applyAdminChange(sw.admins, promote, demote)
		if p, d := gamesettings.AdminDiff(sw.admins, target); len(p)+len(d) > 0 {
			files = append(files, pendingFile{File: world.ServerAdminListFile, Hash: sw.adminCfg.Hash, New: adminListJSON(target)})
		}
	}
	files = append(files, sw.lists.files(e)...)
	return files, errs, nil
}

// applyAdminChange adds the promoted names to current and drops the demoted
// ones, comparing without regard to case.
func applyAdminChange(current, promote, demote []string) []string {
	drop := map[string]bool{}
	for _, n := range demote {
		drop[strings.ToLower(n)] = true
	}
	have := map[string]bool{}
	out := []string{}
	for _, n := range current {
		if k := strings.ToLower(n); !drop[k] {
			have[k] = true
			out = append(out, n)
		}
	}
	for _, n := range promote {
		if k := strings.ToLower(n); !have[k] {
			have[k] = true
			out = append(out, n)
		}
	}
	return out
}

// showPreview stores change and shows what it would do. A change with no
// file left is shown as "Nothing changed" and not stored.
func (h *settingsHandlers) showPreview(w http.ResponseWriter, r *http.Request, u store.User, sw settingsWorld, change pendingChange, changedSince bool) {
	p := h.previewPage(sw, change)
	p.FileChanged = changedSince
	if len(change.Files) > 0 {
		p.Token = h.pending.add(change)
	}
	h.s.page(w, r, http.StatusOK, u.Username, p)
}

// handleConfirm saves a previewed change. Under the world's lock the game
// layer saves a running game, takes the settings snapshot, checks the file is
// the one previewed and writes it (SPEC 11.3).
func (h *settingsHandlers) handleConfirm(w http.ResponseWriter, r *http.Request, u store.User) {
	s := h.s
	sw, ok := h.load(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	id := sw.sum.ID
	token := r.PostFormValue("token")
	expired := func() {
		p := h.formPage(r.Context(), sw, sw.formText(), sw.admins)
		p.Error = i18n.M("settings.error.expired")
		s.page(w, r, http.StatusConflict, u.Username, p)
	}
	c, ok := h.pending.get(token, u.ID, id)
	if !ok {
		expired()
		return
	}
	// Refused before the token is spent, so the admin can confirm the same
	// preview once the world can be changed.
	if !sw.readOnly.IsZero() {
		p := h.formPage(r.Context(), sw, sw.formText(), sw.admins)
		p.Error, p.Section = sw.readOnly, c.Section
		s.page(w, r, http.StatusConflict, u.Username, p)
		return
	}
	// Spent before any write, so one preview saves once.
	if c, ok = h.pending.take(token, u.ID, id); !ok {
		expired()
		return
	}
	if h.moved(sw, c) {
		h.showPreview(w, r, u, sw, *c, true)
		return
	}
	res, err := h.save(r.Context(), actor(u), id, c.Files)
	if err != nil {
		h.saveFailed(w, r, u, id, c, err)
		return
	}
	to := settingsPath(id) + "?saved=1&snap=" + res.Snapshot.Name
	if res.RestartNeeded {
		to += "&restart=1"
	}
	if res.Live {
		to += "&live=1"
	}
	if c.Section != "" && c.Section != settingsSections[0].Key {
		to += "&" + sectionQuery + "=" + c.Section
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// moved reports whether a file of c is no longer as it was at the preview.
// If so it brings c up to the files as they are now: a form change is applied
// again to them, so what moved them is kept; any other change keeps its text
// and takes the new hash, so the diff shows what saving would do to the file
// as it is.
func (h *settingsHandlers) moved(sw settingsWorld, c *pendingChange) bool {
	moved := false
	for _, f := range c.Files {
		moved = moved || sw.config(f.File).Hash != f.Hash
	}
	if !moved {
		return false
	}
	if c.Form != nil {
		if files, errs, err := buildFiles(sw, *c.Form); err == nil && !errs.has() {
			c.Files = files
			return true
		}
	}
	for i, f := range c.Files {
		c.Files[i].Hash = sw.config(f.File).Hash
	}
	return true
}

// config is the file of the world named, as read when the page loaded.
func (sw settingsWorld) config(file string) world.ConfigRead {
	switch file {
	case world.ServerAdminListFile:
		return sw.adminCfg
	case world.ServerBanListFile:
		return sw.lists.banCfg
	case world.ServerWhiteListFile:
		return sw.lists.wlCfg
	}
	return sw.cfg
}

// saveFailed answers a confirmation that did not complete. A file that
// changed under the save is shown as a new preview; anything else is an
// error on the form. When the files were written but the running game could
// not be told of the admin change, the error names what was saved.
func (h *settingsHandlers) saveFailed(w http.ResponseWriter, r *http.Request, u store.User, id string, c *pendingChange, err error) {
	s := h.s
	sw, ok := h.load(w, r, u)
	if !ok {
		return
	}
	var saved, failed []string
	if pe, ok := errors.AsType[*game.PartialSaveError](err); ok {
		saved, failed = pe.Saved, pe.Failed
	}
	rest := &pendingChange{UserID: c.UserID, WorldID: c.WorldID, Raw: c.Raw, Form: c.Form, Section: c.Section}
	for _, f := range c.Files {
		if !slices.Contains(saved, f.File) {
			rest.Files = append(rest.Files, f)
		}
	}
	if errors.Is(err, world.ErrSettingsChanged) || h.moved(sw, rest) {
		h.showPreview(w, r, u, sw, *rest, true)
		return
	}
	status, msg := settingsError(err)
	files := fileNames(c.Files)
	if errors.Is(err, game.ErrSettingsInvalid) {
		// The error names a line and a key, never a value.
		s.log.Warn("settings refused", "world", id, "files", files, "error", err)
	}
	if status == http.StatusInternalServerError || status == http.StatusNotFound || msg.IsZero() {
		s.log.Error("save settings", "path", r.URL.Path, "world", id, "files", files, "error", err)
		status, msg = http.StatusInternalServerError, i18n.M("settings.error.failed")
	}
	p := h.formPage(r.Context(), sw, sw.formText(), sw.admins)
	p.Error, p.Section = msg, c.Section
	if len(saved) > 0 {
		p.Error = i18n.M("settings.error.partial", "saved", strings.Join(saved, ", "), "failed", strings.Join(failed, ", "), "reason", msg)
	}
	s.page(w, r, status, u.Username, p)
}

// settingsError words a refusal of a settings save.
func settingsError(err error) (int, i18n.Msg) {
	switch {
	case errors.Is(err, game.ErrSettingsInvalid):
		return http.StatusUnprocessableEntity, i18n.M("settings.error.invalid")
	case errors.Is(err, world.ErrConfigTooBig):
		return http.StatusRequestEntityTooLarge, i18n.M("settings.error.too_big", "size", i18n.Size(gamesettings.MaxBytes))
	}
	return gameError(err)
}

// save writes the files of a change. With server control the game layer does
// it, because a running game must be saved first and told of an admin change
// (SPEC 6.10, 11.3). With none there is no game to save, so Foreman takes the
// lock and runs the same world function.
func (h *settingsHandlers) save(ctx context.Context, by game.Actor, id string, files []pendingFile) (game.SettingsResult, error) {
	res, err := h.saveFiles(ctx, by, id, files)
	if err == nil {
		// The save took a snapshot and may have pruned older automatic ones,
		// with no task for the Server page's snapshot card to follow (SPEC 6.1).
		h.s.runs.snapshotsChanged()
	}
	return res, err
}

func (h *settingsHandlers) saveFiles(ctx context.Context, by game.Actor, id string, files []pendingFile) (game.SettingsResult, error) {
	s := h.s
	if s.game != nil {
		changes := make([]game.SettingsChange, len(files))
		for i, f := range files {
			changes[i] = game.SettingsChange{File: f.File, Data: f.New, SeenHash: f.Hash}
		}
		return s.game.SaveSettings(ctx, id, by, changes)
	}
	unlock, err := s.worlds.Lock(id)
	if err != nil {
		return game.SettingsResult{}, err
	}
	defer unlock()
	changes := make([]world.ConfigChange, len(files))
	for i, f := range files {
		changes[i] = world.ConfigChange{File: f.File, Data: f.New, SeenHash: f.Hash}
	}
	snap, err := s.worlds.SaveSettingsHeld(id, changes, by.Username, func() error {
		if err := s.addAudit(ctx, by, game.AuditSettingsSave, id, strings.Join(fileNames(files), ", ")); err != nil {
			return fmt.Errorf("record settings save: %w", err)
		}
		return nil
	})
	return game.SettingsResult{Snapshot: snap}, err
}

// SettingsPreviewPage shows what a settings change would do, before it is
// saved (SPEC 11.3, DESIGN 8.10).
type SettingsPreviewPage struct {
	WorldID, WorldName string
	// Token names the pending change the Save button confirms; empty when
	// there is nothing to save.
	Token string
	// Raw is true when the change came from the JSON editor.
	Raw bool
	// Settings holds the changes to server-settings.json.
	Settings []ChangeRow
	// Promote and Demote are the admins to add and remove.
	Promote, Demote []string
	// Banned and Unbanned, WhitelistAdded and WhitelistRemoved are the
	// changes to the other two player lists.
	Banned, Unbanned                 []string
	WhitelistAdded, WhitelistRemoved []string
	// BansLive and WhitelistLive are true when the running game keeps the
	// list, so its change is sent over RCON.
	BansLive, WhitelistLive bool
	Running                 bool
	// FileChanged is true when the file moved on since the preview, so these
	// are the changes against the file as it is now.
	FileChanged bool
	// TidyKept and TidyRemoved are what the next start's autosave tidy
	// would keep and remove; both 0 when the change sets off no tidy
	// (SPEC 11.6).
	TidyKept, TidyRemoved int
}

// PreviewNote is one note the settings preview shows before its steps. ID,
// when set, is the note box's id.
type PreviewNote struct {
	ID   string
	Text i18n.Msg
}

// Notes is the preview page's notes, which the change_game_settings preview
// gives before its steps (SPEC 11.3, 11.6, 21.8): the restart the change
// needs, the autosave tidy it sets off, and admins changed in the running
// game.
func (p SettingsPreviewPage) Notes() []PreviewNote {
	var notes []PreviewNote
	if p.Restart() {
		notes = append(notes, PreviewNote{Text: i18n.M("settings.preview.restart")})
	}
	if p.TidyKept > 0 {
		parts := []i18n.Msg{i18n.M("settings.preview.autosave_keep", "count", p.TidyKept)}
		if p.TidyRemoved > 0 {
			parts = append(parts, i18n.M("settings.preview.autosave_remove", "count", p.TidyRemoved))
		}
		parts = append(parts, i18n.M("settings.preview.autosave_snapshot"))
		notes = append(notes, PreviewNote{ID: "autosave-tidy", Text: join(parts[0], parts[1:]...)})
	}
	if p.AdminsLive() {
		notes = append(notes, PreviewNote{Text: i18n.M("settings.preview.admins_live")})
	}
	return notes
}

// Will is the preview page's numbered steps, which the change_game_settings
// preview gives after the page's notes (SPEC 11.3, 21.8).
func (p SettingsPreviewPage) Will() []i18n.Msg {
	write := func(file string) i18n.Msg { return i18n.M("settings.preview.step_write", "file", i18n.Code(file)) }
	live := func(file string) i18n.Msg { return i18n.M("settings.preview.step_list_live", "file", i18n.Code(file)) }
	var will []i18n.Msg
	if p.Running {
		will = append(will, i18n.M("settings.preview.step_save_game"))
	}
	will = append(will, i18n.M("settings.preview.step_snapshot", "world", p.WorldName))
	if len(p.Settings) > 0 {
		will = append(will, write(p.File()))
	}
	if p.Admins() {
		if p.Running {
			will = append(will, i18n.M("settings.preview.step_admins_live", "file", i18n.Code(p.AdminFile())))
		} else {
			will = append(will, write(p.AdminFile()))
		}
	}
	if p.Bans() {
		if p.BansLive {
			will = append(will, live(p.BanFile()))
		} else {
			will = append(will, write(p.BanFile()))
		}
	}
	if p.WhitelistChanged() {
		if p.WhitelistLive {
			will = append(will, live(p.WhitelistFile()))
		} else {
			will = append(will, write(p.WhitelistFile()))
		}
	}
	return will
}

// ChangeRow is one key that differs.
type ChangeRow struct {
	Word           i18n.Msg
	Key            string
	Old, New       string
	HasOld, HasNew bool
	// Secret rows show no value, only what will happen to it.
	Secret     bool
	SecretNote i18n.Msg
	Unknown    bool
}

func (SettingsPreviewPage) templateName() string { return "settingspreview" }
func (SettingsPreviewPage) navItem() string      { return PathWorlds }

// Tabs are the world's pages, with Settings current (DESIGN 6).
func (p SettingsPreviewPage) Tabs() WorldTabs {
	return settingsTabs(p.WorldID, true)
}

func (p SettingsPreviewPage) WorldPath() string     { return worldPath(p.WorldID) }
func (p SettingsPreviewPage) ConfirmPath() string   { return settingsConfirmPath(p.WorldID) }
func (p SettingsPreviewPage) SnapshotsPath() string { return snapshotsPath(p.WorldID) }
func (SettingsPreviewPage) File() string            { return gamesettings.FileServerSettings }
func (SettingsPreviewPage) AdminFile() string       { return world.ServerAdminListFile }

// BackPath returns to the form or editor with the edits kept, or to a fresh
// one when there is nothing to keep.
func (p SettingsPreviewPage) BackPath() string {
	to := settingsPath(p.WorldID)
	if p.Raw {
		to = settingsRawPath(p.WorldID, gamesettings.FileServerSettings)
	}
	if p.Token != "" {
		to += "?edit=" + p.Token
	}
	return to
}

// Nothing is true when the change holds no difference.
func (p SettingsPreviewPage) Nothing() bool {
	return len(p.Settings) == 0 && len(p.Promote)+len(p.Demote) == 0 && !p.Bans() && !p.WhitelistChanged()
}

// Bans is true when the ban list changes.
func (p SettingsPreviewPage) Bans() bool { return len(p.Banned)+len(p.Unbanned) > 0 }

// WhitelistChanged is true when the whitelist changes.
func (p SettingsPreviewPage) WhitelistChanged() bool {
	return len(p.WhitelistAdded)+len(p.WhitelistRemoved) > 0
}

func (SettingsPreviewPage) BanFile() string       { return world.ServerBanListFile }
func (SettingsPreviewPage) WhitelistFile() string { return world.ServerWhiteListFile }

// Admins is true when the admin list changes.
func (p SettingsPreviewPage) Admins() bool { return len(p.Promote)+len(p.Demote) > 0 }

// Restart is true when a running game needs a restart to use the change.
func (p SettingsPreviewPage) Restart() bool { return p.Running && len(p.Settings) > 0 }

// AdminsLive is true when a running game takes the admin change at once.
func (p SettingsPreviewPage) AdminsLive() bool { return p.Running && p.Admins() }

func (p SettingsPreviewPage) RestartPath() string { return worldURL(PathGameRestart, p.WorldID) }

// previewPage works out the diff of change against the files as they are now.
func (h *settingsHandlers) previewPage(sw settingsWorld, change pendingChange) SettingsPreviewPage {
	p := SettingsPreviewPage{WorldID: sw.sum.ID, WorldName: sw.sum.Name, Raw: change.Raw, Running: sw.running}
	for _, f := range change.Files {
		switch f.File {
		case world.ServerSettingsFile:
			p.Settings = changeRows(sw.line, gamesettings.Diff(sw.cfg.Data, f.New))
			p.TidyKept, p.TidyRemoved = h.tidyCounts(sw, f.New)
		case world.ServerAdminListFile:
			if next, err := gamesettings.ParseAdminList(f.New); err == nil {
				p.Promote, p.Demote = gamesettings.AdminDiff(sw.admins, next)
			}
		case world.ServerBanListFile:
			if next, err := gamesettings.ParseBanList(f.New); err == nil {
				p.Banned, p.Unbanned = gamesettings.AdminDiff(sw.lists.banNames(), gamesettings.BanNames(next))
			}
		case world.ServerWhiteListFile:
			if next, err := gamesettings.ParseWhitelist(f.New); err == nil {
				p.WhitelistAdded, p.WhitelistRemoved = gamesettings.AdminDiff(sw.lists.whitelist, next)
			}
		}
	}
	p.BansLive, p.WhitelistLive = sw.running, sw.running && sw.lists.kept
	return p
}

// tidyCounts is what the next start's autosave tidy would do when the
// change lowers the slots (SPEC 11.6). A failure only leaves the note out.
func (h *settingsHandlers) tidyCounts(sw settingsWorld, next []byte) (kept, removed int) {
	old := sw.cfg.Data
	if !sw.cfg.Found {
		old = []byte("{}")
	}
	was, _, okOld := gamesettings.AutosaveSlots(old)
	slots, interval, ok := gamesettings.AutosaveSlots(next)
	if !ok || !okOld || slots >= was || interval == 0 {
		return 0, 0
	}
	kept, removed, err := h.s.worlds.AutosaveTidyCounts(sw.sum.ID, slots)
	if err != nil {
		h.s.log.Warn("could not count the autosaves for the settings preview", "world", sw.sum.ID, "error", err)
		return 0, 0
	}
	return kept, removed
}

func changeRows(line string, changes []gamesettings.Change) []ChangeRow {
	rows := make([]ChangeRow, 0, len(changes))
	for _, c := range changes {
		row := ChangeRow{Key: c.Key, Secret: c.Secret}
		switch c.Kind {
		case gamesettings.KindAdded:
			row.Word = i18n.M("settings.diff.added")
		case gamesettings.KindChanged:
			row.Word = i18n.M("settings.diff.changed")
		default:
			row.Word = i18n.M("settings.diff.removed")
		}
		if c.Secret {
			switch c.Kind {
			case gamesettings.KindAdded:
				row.SecretNote = i18n.M("settings.diff.secret_added")
			case gamesettings.KindChanged:
				row.SecretNote = i18n.M("settings.diff.secret_changed")
			default:
				row.SecretNote = i18n.M("settings.diff.secret_removed")
			}
		} else {
			row.Old, row.HasOld = c.Old, c.Kind != gamesettings.KindAdded
			row.New, row.HasNew = c.New, c.Kind != gamesettings.KindRemoved
		}
		row.Unknown = gamesettings.UnknownKey(gamesettings.FileServerSettings, line, c.Key)
		rows = append(rows, row)
	}
	return rows
}
