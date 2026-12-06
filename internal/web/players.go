package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Player actions (SPEC 8.2, DESIGN 8.12). Every action posts to one path
// with the player's name in a "name" field, so the name never needs escaping
// in a path; kick and ban confirm first at the same path.
const PathPlayerAction = "/worlds/{id}/players/{action}"

// returnField names the form and query value that says where a player action
// goes back to (checked as SPEC 14.17).
const returnField = "return"

func playerPath(id, action string) string {
	return strings.Replace(worldURL(PathPlayerAction, id), "{action}", action, 1)
}

func (s *server) playersRoutes() {
	s.mux.HandleFunc("GET "+PathPlayerAction, s.requireUser(s.handlePlayerConfirm))
	s.mux.HandleFunc("POST "+PathPlayerAction, s.requireUser(s.handlePlayerAction))
}

// PlayerResult is the outcome of one player action, shown once on the page
// the action went back to (DESIGN 8.12, 8.13).
type PlayerResult struct {
	WorldID, WorldName string
	Action             game.PlayerAction
	Name               string
	// Reason is, after an unban, the reason the ban had, so Undo bans again
	// with it.
	Reason string
	// Error is zero when the action was done.
	Error i18n.Msg
	// Reply is the game's own answer, in English: why it refused, or what it
	// said when it did the action (often nothing).
	Reply string
	// NameError is true when the name failed the check of SPEC 14.9, so the
	// page shows it as a field error where it has the field.
	NameError bool
	// Return is the page the result is for; only that page shows it.
	Return string
	at     time.Time
}

// Done is the result sentence of a done action.
func (p PlayerResult) Done() i18n.Msg {
	n, w := p.Name, p.WorldName
	switch p.Action {
	case game.PlayerKick:
		return i18n.M("players.done.kicked", "name", n, "world", w)
	case game.PlayerBan:
		return i18n.M("players.done.banned", "name", n, "world", w)
	case game.PlayerUnban:
		return i18n.M("players.done.unbanned", "name", n, "world", w)
	case game.PlayerPromote:
		return i18n.M("players.done.promoted", "name", n, "world", w)
	case game.PlayerDemote:
		return i18n.M("players.done.demoted", "name", n, "world", w)
	case game.PlayerWhitelistAdd:
		return i18n.M("players.done.whitelist_added", "name", n, "world", w)
	}
	return i18n.M("players.done.whitelist_removed", "name", n, "world", w)
}

// UndoAction is the action that undoes this one, "" when there is none.
func (p PlayerResult) UndoAction() string {
	switch p.Action {
	case game.PlayerPromote:
		return string(game.PlayerDemote)
	case game.PlayerDemote:
		return string(game.PlayerPromote)
	case game.PlayerBan:
		return string(game.PlayerUnban)
	case game.PlayerUnban:
		return string(game.PlayerBan)
	case game.PlayerWhitelistAdd:
		return string(game.PlayerWhitelistRemove)
	case game.PlayerWhitelistRemove:
		return string(game.PlayerWhitelistAdd)
	}
	return ""
}

// UndoHidden is the Undo button's whole name, which says what it does.
func (p PlayerResult) UndoHidden() i18n.Msg {
	switch p.Action {
	case game.PlayerPromote:
		return i18n.M("players.undo.demote", "name", p.Name)
	case game.PlayerDemote:
		return i18n.M("players.undo.promote", "name", p.Name)
	case game.PlayerUnban:
		return i18n.M("players.undo.ban", "name", p.Name)
	case game.PlayerWhitelistAdd:
		return i18n.M("players.undo.whitelist_remove", "name", p.Name)
	}
	return i18n.M("players.undo.whitelist_add", "name", p.Name)
}

// UndoPath is where Undo posts.
func (p PlayerResult) UndoPath() string { return playerPath(p.WorldID, p.UndoAction()) }

// IsBan is true for a ban, whose undo is shown as "Unban" rather than Undo.
func (p PlayerResult) IsBan() bool { return p.Action == game.PlayerBan }

// resultLife is how long a player action result waits to be shown, so a
// result never shown cannot appear with a live Undo much later.
const resultLife = time.Minute

// playerResults keeps each user's last player action result until the page
// it went back to shows it, so a reload drops it.
type playerResults struct {
	mu     sync.Mutex
	byUser map[int64]PlayerResult
	now    func() time.Time
}

func (p *playerResults) put(userID int64, r PlayerResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r.at = p.now()
	p.byUser[userID] = r
}

// forget drops every result of a deleted world.
func (p *playerResults) forget(worldID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for user, r := range p.byUser {
		if r.WorldID == worldID {
			delete(p.byUser, user)
		}
	}
}

// take returns and forgets the user's result for the world when it went back
// to path and is under a minute old, or returns nil.
func (p *playerResults) take(userID int64, worldID, path string) *PlayerResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.byUser[userID]
	if !ok || r.WorldID != worldID || r.Return != path {
		return nil
	}
	delete(p.byUser, userID)
	if p.now().Sub(r.at) > resultLife {
		return nil
	}
	return &r
}

// PlayerActionPage confirms a kick or a ban (SPEC 8.2, DESIGN 8.12).
type PlayerActionPage struct {
	World  world.Summary
	Action game.PlayerAction
	Name   string
	Reason string
	// Return is the checked page Cancel and the result go back to; empty
	// means the Server page.
	Return string
	// Online is true when the player is known to be in the game, Gone when
	// they are known not to be. Neither when the game cannot say.
	Online, Gone bool
	// Stopped is true for a ban while no game runs: Foreman writes the
	// world's ban list after the settings snapshot (SPEC 8.3).
	Stopped bool
	// Error says why nothing can be sent now, for one that the game is not
	// running; the page then has no button.
	Error       i18n.Msg
	ReasonError i18n.Msg
}

// Will is the confirm page's list of what a kick or ban does, which the
// kick_player and ban_player previews give too (SPEC 8.2, 21.8).
func (p PlayerActionPage) Will() []i18n.Msg {
	if !p.IsBan() {
		return []i18n.Msg{i18n.M("players.kick.will_disconnect", "name", p.Name), i18n.M("players.kick.no_snapshot")}
	}
	if p.Stopped {
		return []i18n.Msg{i18n.M("players.ban.will_list", "name", p.Name), i18n.M("players.ban.snapshot_first")}
	}
	var will []i18n.Msg
	if !p.Gone {
		will = append(will, i18n.M("players.ban.will_disconnect", "name", p.Name))
	}
	return append(will, i18n.M("players.ban.will_list", "name", p.Name), i18n.M("players.ban.no_snapshot"))
}

func (PlayerActionPage) templateName() string { return "playeraction" }
func (PlayerActionPage) navItem() string      { return PathServer }
func (p PlayerActionPage) hasErrors() bool    { return !p.ReasonError.IsZero() || !p.Error.IsZero() }

// Problems lists the reason field's error for the summary.
func (p PlayerActionPage) Problems() []Problem {
	return problems(Problem{"player-reason", p.ReasonError})
}

func (p PlayerActionPage) Path() string { return playerPath(p.World.ID, string(p.Action)) }
func (p PlayerActionPage) IsBan() bool  { return p.Action == game.PlayerBan }

// Back is where Cancel goes.
func (p PlayerActionPage) Back() string {
	if p.Return != "" {
		return p.Return
	}
	return PathServer
}

func (PlayerActionPage) MaxReason() int { return gamesettings.MaxReasonChars }

// playerAction reads the action from the path, answering 404 itself for one
// that is not a player action, or, when confirm is set, one that needs no
// confirmation.
func (s *server) playerAction(w http.ResponseWriter, r *http.Request, u store.User, confirm bool) (game.PlayerAction, bool) {
	a := game.PlayerAction(r.PathValue("action"))
	if !a.Known() || (confirm && !a.TakesReason()) {
		s.notFound(w, r, u)
		return "", false
	}
	return a, true
}

// handlePlayerConfirm shows the kick or ban confirmation. It runs the checks
// the action would, so a problem shows here and not after the click
// (SPEC 17.8). A name that fails the check goes back to the page it came
// from as a field error, never sent.
func (s *server) handlePlayerConfirm(w http.ResponseWriter, r *http.Request, u store.User) {
	action, ok := s.playerAction(w, r, u, true)
	if !ok {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	q := r.URL.Query()
	p, valid := s.playerConfirmPage(r.Context(), sum, action, q.Get("name"))
	p.Return = returnPath(q.Get(returnField))
	if action == game.PlayerBan && !p.Error.IsZero() && s.playerMode(sum) == playerModeFiles {
		p.Error, p.Stopped, p.Gone = i18n.Msg{}, true, true
	}
	if !valid {
		s.playerResults.put(u.ID, PlayerResult{WorldID: sum.ID, WorldName: sum.Name, Action: action, Name: p.Name,
			Error: i18n.M("players.error.name", "max", gamesettings.MaxNameBytes), NameError: true, Return: p.Back()})
		http.Redirect(w, r, p.Back(), http.StatusSeeOther) //nolint:gosec // Return passed returnPath (SPEC 14.17)
		return
	}
	s.page(w, r, http.StatusOK, u.Username, p)
}

// playerConfirmPage builds the kick or ban confirmation for name without a
// request, running the checks the action would (SPEC 17.8). valid is false
// when name fails the check of SPEC 14.9, so nothing may be sent. The MCP
// kick and ban tools use it too. Return is left for the caller.
func (s *server) playerConfirmPage(ctx context.Context, sum world.Summary, action game.PlayerAction, name string) (p PlayerActionPage, valid bool) {
	p = PlayerActionPage{World: sum, Action: action, Name: name}
	if err := game.CheckPlayerAction(action, name, ""); err != nil {
		return p, false
	}
	if s.game.Status(sum.ID).State != game.StateRunning {
		p.Error = i18n.M("players.error.not_running", "world", sum.Name)
	} else if o := s.online(ctx, sum.ID); o.Asked && !o.Failed {
		p.Online = slices.ContainsFunc(o.Names, func(n string) bool { return strings.EqualFold(n, p.Name) })
		p.Gone = !p.Online
	}
	return p, true
}

// handlePlayerAction sends one player action to the running game and goes
// back to the page it came from, which shows the result once (DESIGN 8.12).
// A reason refused on the confirmation shows that page again.
func (s *server) handlePlayerAction(w http.ResponseWriter, r *http.Request, u store.User) {
	action, ok := s.playerAction(w, r, u, false)
	if !ok {
		return
	}
	sum, ok := s.findWorld(w, r, u)
	if !ok {
		return
	}
	if !s.readForm(w, r) {
		return
	}
	name, reason := r.PostFormValue("name"), r.PostFormValue("reason")
	back := returnPath(r.PostFormValue(returnField))
	res := PlayerResult{WorldID: sum.ID, WorldName: sum.Name, Action: action, Name: name}
	if action == game.PlayerUnban {
		res.Reason = s.banReason(sum.ID, name)
	}
	var reply string
	var err error
	if _, listed := playerListFiles[action]; listed && s.playerMode(sum) == playerModeFiles {
		err = s.editPlayerList(r.Context(), sum, actor(u), action, name, reason)
	} else {
		reply, err = s.game.Player(r.Context(), sum.ID, actor(u), action, name, reason)
	}
	res.Reply = reply
	if errors.Is(err, game.ErrPlayerReason) && action.TakesReason() {
		p := PlayerActionPage{World: sum, Action: action, Name: name, Reason: reason, Return: back,
			ReasonError: i18n.M("players.error.reason", "max", gamesettings.MaxReasonChars)}
		s.page(w, r, http.StatusBadRequest, u.Username, p)
		return
	}
	if err != nil {
		res.Error, res.Reply, res.NameError = s.playerError(r.URL.Path, sum, name, err)
	}
	if back == "" {
		back = PathServer
	}
	res.Return = back
	s.playerResults.put(u.ID, res)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// banReason is the reason the ban list gives name, or "" when it has none
// that could be sent again.
func (s *server) banReason(id, name string) string {
	read, err := s.worlds.ReadConfig(id, world.ServerBanListFile)
	if err != nil || !read.Found {
		return ""
	}
	return banReasonIn(read.Data, name)
}

// banReasonIn finds name's reason in the text of a ban list, comparing names
// without regard to case, as the game does.
func banReasonIn(data []byte, name string) string {
	bans, err := gamesettings.ParseBanList(data)
	if err != nil {
		return ""
	}
	for _, b := range bans {
		if strings.EqualFold(b.Name, name) && gamesettings.ValidateReason(b.Reason) == nil {
			return b.Reason
		}
	}
	return ""
}

// playerError words a player action that was not done.
func (s *server) playerError(path string, sum world.Summary, name string, err error) (msg i18n.Msg, reply string, nameErr bool) {
	if refused, ok := errors.AsType[*game.PlayerRefusedError](err); ok {
		return i18n.M("players.error.refused", "name", name, "world", sum.Name), refused.Reply, false
	}
	switch {
	case errors.Is(err, game.ErrPlayerName):
		return i18n.M("players.error.name", "max", gamesettings.MaxNameBytes), "", true
	case errors.Is(err, game.ErrPlayerReason):
		return i18n.M("players.error.reason", "max", gamesettings.MaxReasonChars), "", false
	case errors.Is(err, game.ErrWhitelistOff):
		return i18n.M("players.error.whitelist_off", "world", sum.Name), "", false
	case errors.Is(err, game.ErrRCONUnreachable):
		return i18n.M("players.error.rcon", "name", name, "world", sum.Name), "", false
	case errors.Is(err, game.ErrNotRunning):
		return i18n.M("players.error.not_running", "world", sum.Name), "", false
	case errors.Is(err, errPlayerListBroken):
		return i18n.M("players.error.list_broken", "name", name, "world", sum.Name), "", false
	}
	status, msg := gameError(err)
	if status == http.StatusInternalServerError || msg.IsZero() {
		s.log.Error("player action", "path", path, "world", sum.ID, "error", err)
		msg = i18n.M("players.error.failed", "world", sum.Name)
	}
	return msg, "", false
}
