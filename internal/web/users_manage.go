package web

// Renaming a user, resetting another user's password, and blocking or
// unblocking another user, on the Users tab (SPEC 12.12).

import (
	"errors"
	"net/http"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
)

// Audit actions of SPEC 12.9.
const (
	AuditUserRename    = "user-rename"
	AuditPasswordReset = "password-reset"
	AuditUserBlock     = "user-block"
	AuditUserUnblock   = "user-unblock"
)

// Done messages the Users tab shows after a redirect.
const (
	userDoneRenamed   = "renamed"
	userDoneBlocked   = "blocked"
	userDoneUnblocked = "unblocked"
)

func (s *server) userManageRoutes() {
	base := usersPath() + "/{id}/"
	s.mux.HandleFunc("GET "+base+"rename", s.requireUser(s.handleUserRenameForm))
	s.mux.HandleFunc("POST "+base+"rename", s.requireUser(s.handleUserRename))
	s.mux.HandleFunc("GET "+base+"password-reset", s.requireUser(s.handlePasswordResetAsk))
	s.mux.HandleFunc("POST "+base+"password-reset", s.requireUser(s.handlePasswordReset))
	s.mux.HandleFunc("GET "+base+"block", s.requireUser(s.handleUserBlockAsk))
	s.mux.HandleFunc("POST "+base+"block", s.requireUser(s.handleUserBlock))
	s.mux.HandleFunc("POST "+base+"unblock", s.requireUser(s.handleUserUnblock))
}

// UserRenamePage is the form that renames a user.
type UserRenamePage struct {
	User      UserRow
	Name      string
	NameError i18n.Msg
}

func (UserRenamePage) templateName() string { return "userrename" }
func (UserRenamePage) navItem() string      { return generalPath() }

// BackPath is the Users tab.
func (UserRenamePage) BackPath() string { return usersPath() }

func (p UserRenamePage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists the form's errors.
func (p UserRenamePage) Problems() []Problem {
	return problems(Problem{"rename-name", p.NameError})
}

// UserConfirmPage asks before a password reset or a block: the question,
// what the action will do, and the button that does it.
type UserConfirmPage struct {
	Question i18n.Msg
	Lines    []i18n.Msg
	Path     string
	Button   i18n.Msg
	ButtonID string
	Cancel   i18n.Msg
}

func (UserConfirmPage) templateName() string { return "userconfirm" }
func (UserConfirmPage) navItem() string      { return generalPath() }

// BackPath is the Users tab.
func (UserConfirmPage) BackPath() string { return usersPath() }

// resetConfirm asks before user t's password is reset.
func resetConfirm(t UserRow) UserConfirmPage {
	return UserConfirmPage{
		Question: i18n.M("users.reset.question", "name", t.Username),
		Lines:    []i18n.Msg{i18n.M("users.reset.new"), i18n.M("users.reset.signout"), i18n.M("users.reset.once")},
		Path:     t.ResetPath(),
		Button:   i18n.M("users.reset.button"),
		ButtonID: "act-user-reset",
		Cancel:   i18n.M("users.reset.cancel"),
	}
}

// blockConfirm asks before user t is blocked.
func blockConfirm(t UserRow) UserConfirmPage {
	return UserConfirmPage{
		Question: i18n.M("users.block.question", "name", t.Username),
		Lines: []i18n.Msg{i18n.M("users.block.signout"), i18n.M("users.block.signin"),
			i18n.M("users.block.tokens"), i18n.M("users.block.undo")},
		Path:     t.BlockPath(),
		Button:   i18n.M("users.block.button"),
		ButtonID: "act-user-block",
		Cancel:   i18n.M("users.block.cancel"),
	}
}

// OnceSecret is a secret shown once, with its warning and copy button
// (oncesecret.html). ID is the field's id and the base of its parts' ids.
type OnceSecret struct {
	ID                        string
	Value                     string
	Label, Once, Copy, Copied i18n.Msg
}

// UserResetDonePage shows the new password, once: it is only ever in the
// answer to the reset's POST, which, like every signed-in page, is sent
// with no-store (SPEC 12.12, 14.19).
type UserResetDonePage struct {
	User     UserRow
	Password string
}

func (UserResetDonePage) templateName() string { return "userresetdone" }
func (UserResetDonePage) navItem() string      { return generalPath() }

// BackPath is the Users tab.
func (UserResetDonePage) BackPath() string { return usersPath() }

// Secret is the password in its one-time field.
func (p UserResetDonePage) Secret() OnceSecret {
	return OnceSecret{
		ID: "reset-password", Value: p.Password,
		Label: i18n.M("users.reset.done.label"), Once: i18n.M("users.reset.done.once"),
		Copy: i18n.M("users.reset.done.copy"), Copied: i18n.M("users.reset.done.copied"),
	}
}

// renameTarget is targetUser for a rename, which refuses a proxy user: the
// proxy finds a user by name, so a new name would only make a new user at
// their next visit (SPEC 12.12).
func (s *server) renameTarget(w http.ResponseWriter, r *http.Request, u store.User) (store.User, bool) {
	t, ok := s.targetUser(w, r, u, i18n.Msg{})
	if ok && signInKind(t) == SignInProxy {
		s.page(w, r, http.StatusForbidden, u.Username, ErrorPage{Status: http.StatusForbidden, Detail: i18n.M("users.rename.proxy")})
		return store.User{}, false
	}
	return t, ok
}

func (s *server) handleUserRenameForm(w http.ResponseWriter, r *http.Request, u store.User) {
	t, ok := s.renameTarget(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, UserRenamePage{User: userRow(t, u.ID), Name: t.Username})
}

// handleUserRename renames a user. Usernames stay unique whatever their
// case; the store's unique index decides, so two renames cannot race to
// the same name (SPEC 12.12).
func (s *server) handleUserRename(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	t, ok := s.renameTarget(w, r, u)
	if !ok {
		return
	}
	name, problem := checkUsername(r.PostFormValue("username"))
	if problem.IsZero() && name == t.Username {
		// Nothing to change, so nothing to audit.
		http.Redirect(w, r, usersPath(), http.StatusSeeOther)
		return
	}
	var found bool
	var err error
	if problem.IsZero() {
		found, err = s.store.RenameUser(r.Context(), t.ID, u.ID, name)
		switch {
		case errors.Is(err, store.ErrUsernameTaken):
			problem = i18n.M("users.rename.taken")
		case err != nil:
			s.fail(w, r, "rename user", err)
			return
		case !found:
			s.notFound(w, r, u)
			return
		}
	}
	if !problem.IsZero() {
		s.page(w, r, http.StatusUnprocessableEntity, u.Username, UserRenamePage{User: userRow(t, u.ID), Name: name, NameError: problem})
		return
	}
	s.log.Info("user renamed", "from", clip(t.Username), "to", clip(name), "by", clip(u.Username))
	s.audit(r.Context(), actor(u), AuditUserRename, "", "from "+t.Username+" to "+name)
	http.Redirect(w, r, usersPath()+"?done="+userDoneRenamed, http.StatusSeeOther)
}

// resetTarget is targetUser for a password reset. Only a user who has a
// password can have it reset: a password would let a proxy or single
// sign-on user past the proxy or the identity provider (SPEC 12.12).
func (s *server) resetTarget(w http.ResponseWriter, r *http.Request, u store.User) (store.User, bool) {
	t, ok := s.targetUser(w, r, u, i18n.M("users.reset.self"))
	if ok && signInKind(t) != SignInPassword {
		s.page(w, r, http.StatusForbidden, u.Username, ErrorPage{Status: http.StatusForbidden, Detail: i18n.M("users.reset.managed")})
		return store.User{}, false
	}
	return t, ok
}

func (s *server) handlePasswordResetAsk(w http.ResponseWriter, r *http.Request, u store.User) {
	t, ok := s.resetTarget(w, r, u)
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, resetConfirm(userRow(t, u.ID)))
}

// handlePasswordReset gives another user a new random password, ends their
// sessions, and shows the password once, in this answer only. It is never
// logged, stored in plain text or written to the audit log (SPEC 12.12).
func (s *server) handlePasswordReset(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	t, ok := s.resetTarget(w, r, u)
	if !ok {
		return
	}
	password := auth.RandomPassword()
	hash, err := auth.Hash(password)
	if err != nil {
		s.fail(w, r, "hash password", err)
		return
	}
	found, err := s.store.ResetPasswordEndSessions(r.Context(), t.ID, u.ID, hash)
	if err != nil {
		s.fail(w, r, "reset password", err)
		return
	}
	if !found {
		s.notFound(w, r, u)
		return
	}
	s.log.Info("password reset", "username", clip(t.Username), "by", clip(u.Username))
	s.audit(r.Context(), actor(u), AuditPasswordReset, "", t.Username)
	s.page(w, r, http.StatusOK, u.Username, UserResetDonePage{User: userRow(t, u.ID), Password: password})
}

func (s *server) handleUserBlockAsk(w http.ResponseWriter, r *http.Request, u store.User) {
	t, ok := s.targetUser(w, r, u, i18n.M("users.block.self"))
	if !ok {
		return
	}
	s.page(w, r, http.StatusOK, u.Username, blockConfirm(userRow(t, u.ID)))
}

// handleUserBlock blocks another user and ends their sessions. The store
// also requires that the admin blocking is still an unblocked admin, so
// Foreman always keeps one and two admins cannot block each other
// (SPEC 12.12). Blocking a user already blocked changes nothing.
func (s *server) handleUserBlock(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	t, ok := s.targetUser(w, r, u, i18n.M("users.block.self"))
	if !ok {
		return
	}
	done, err := s.store.BlockUser(r.Context(), t.ID, u.ID)
	if err != nil {
		s.fail(w, r, "block user", err)
		return
	}
	if done {
		s.log.Info("user blocked", "username", clip(t.Username), "by", clip(u.Username))
		s.audit(r.Context(), actor(u), AuditUserBlock, "", t.Username)
	}
	http.Redirect(w, r, usersPath()+"?done="+userDoneBlocked, http.StatusSeeOther)
}

// handleUserUnblock lets a blocked user sign in again. The sessions the
// block ended stay ended (SPEC 12.12).
func (s *server) handleUserUnblock(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.readForm(w, r) {
		return
	}
	// A blocked user cannot be signed in, so the self-refusal has no
	// message of its own.
	t, ok := s.targetUser(w, r, u, i18n.Msg{})
	if !ok {
		return
	}
	done, err := s.store.UnblockUser(r.Context(), t.ID, u.ID)
	if err != nil {
		s.fail(w, r, "unblock user", err)
		return
	}
	if done {
		s.log.Info("user unblocked", "username", clip(t.Username), "by", clip(u.Username))
		s.audit(r.Context(), actor(u), AuditUserUnblock, "", t.Username)
	}
	http.Redirect(w, r, usersPath()+"?done="+userDoneUnblocked, http.StatusSeeOther)
}
