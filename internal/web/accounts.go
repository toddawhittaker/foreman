package web

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"golang.org/x/text/unicode/norm"
)

const (
	maxUsernameChars = 64
	// maxLoggedUsername keeps a hostile username from flooding the log.
	maxLoggedUsername = 64
)

// checkUsername trims name, puts it in Unicode NFC form, and returns a
// problem in plain words, or a zero Msg. NFC keeps one spelling of a name
// whichever form a browser, proxy or identity provider sends (SPEC 12.12).
func checkUsername(name string) (clean string, problem i18n.Msg) {
	clean = norm.NFC.String(strings.TrimSpace(name))
	switch {
	case clean == "":
		return clean, i18n.M("accounts.username.missing")
	case utf8.RuneCountInString(clean) > maxUsernameChars:
		return clean, i18n.M("accounts.username.long", "count", maxUsernameChars)
	case strings.IndexFunc(clean, unicode.IsControl) >= 0:
		return clean, i18n.M("accounts.username.control")
	}
	return clean, i18n.Msg{}
}

// readForm parses the body of a POST. It answers the request itself and
// returns false when the body is unreadable or over the size cap.
func (s *server) readForm(w http.ResponseWriter, r *http.Request) bool {
	err := r.ParseForm()
	if err == nil {
		return true
	}
	status := http.StatusBadRequest
	detail := i18n.M("common.form.unreadable")
	if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
		status = http.StatusRequestEntityTooLarge
		detail = i18n.M("common.form.too_large")
	}
	s.page(w, r, status, "", ErrorPage{Status: status, Detail: detail})
	return false
}

func (s *server) handleSetupForm(w http.ResponseWriter, r *http.Request) {
	has, err := s.store.HasUsers(r.Context())
	if err != nil {
		s.fail(w, r, "check for users", err)
		return
	}
	if has {
		http.Redirect(w, r, PathSignIn, http.StatusSeeOther)
		return
	}
	s.page(w, r, http.StatusOK, "", SetupPage{MinPasswordLength: auth.MinPasswordChars})
}

// handleSetup creates the first admin (SPEC 12.3). The store makes the
// create atomic, so two racing posts cannot both succeed.
func (s *server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.setupOriginAllowed(r) {
		s.log.Info("setup refused: the page is not at FOREMAN_PUBLIC_URL", "client", auth.ClientAddr(r, s.cfg.TrustedProxies))
		s.page(w, r, http.StatusForbidden, "", ErrorPage{Status: http.StatusForbidden, Detail: i18n.M("accounts.setup.wrong_origin")})
		return
	}
	has, err := s.store.HasUsers(ctx)
	if err != nil {
		s.fail(w, r, "check for users", err)
		return
	}
	if has {
		http.Redirect(w, r, PathSignIn, http.StatusSeeOther)
		return
	}
	if !s.readForm(w, r) {
		return
	}
	username, usernameProblem := checkUsername(r.PostFormValue("username"))
	password, confirm := r.PostFormValue("password"), r.PostFormValue("confirm")
	pg := SetupPage{Username: username, UsernameError: usernameProblem, MinPasswordLength: auth.MinPasswordChars}
	switch {
	case password == "":
		pg.PasswordError = i18n.M("accounts.setup.password.missing")
	case len(password) > auth.MaxPasswordBytes:
		pg.PasswordError = i18n.M("accounts.setup.password.long", "count", auth.MaxPasswordBytes)
	case auth.CheckPassword(password) != nil:
		pg.PasswordError = i18n.M("accounts.setup.password.short", "count", auth.MinPasswordChars)
	}
	if confirm == "" {
		pg.ConfirmError = i18n.M("accounts.setup.confirm.missing")
	} else if confirm != password {
		pg.ConfirmError = i18n.M("accounts.setup.confirm.mismatch")
	}
	if !pg.UsernameError.IsZero() || !pg.PasswordError.IsZero() || !pg.ConfirmError.IsZero() {
		s.page(w, r, http.StatusBadRequest, "", pg)
		return
	}

	hash, err := auth.HashLimited(password)
	if errors.Is(err, auth.ErrBusy) {
		s.log.Info("setup refused: busy", "client", auth.ClientAddr(r, s.cfg.TrustedProxies))
		w.Header().Set("Retry-After", "1")
		s.page(w, r, http.StatusServiceUnavailable, "", ErrorPage{Status: http.StatusServiceUnavailable, Detail: i18n.M("accounts.signin.busy")})
		return
	}
	if err != nil {
		s.fail(w, r, "hash password", err)
		return
	}
	u, err := s.store.CreateFirstAdmin(ctx, username, hash, s.now())
	if errors.Is(err, store.ErrAdminExists) {
		http.Redirect(w, r, PathSignIn, http.StatusSeeOther)
		return
	}
	if err != nil {
		s.fail(w, r, "create first admin", err)
		return
	}
	s.log.Info("first admin created", "username", clip(u.Username))
	s.audit(ctx, actor(u), AuditUserCreate, "", "setup")
	if err := s.sessions.Start(ctx, w, u.ID); err != nil {
		s.fail(w, r, "start session", err)
		return
	}
	http.Redirect(w, r, s.home(), http.StatusSeeOther)
}

// setupOriginAllowed reports whether a setup post came from a page Foreman
// serves (SPEC 12.3). The cross-origin check accepts an Origin equal to
// Host, which a page that rebinds its own name to Foreman's address meets.
// Such a page's Origin still carries its own name, and a proxy rewrites
// Host but not Origin, so with FOREMAN_PUBLIC_URL set the Origin must name
// that URL's host, a literal IP address or localhost, none of which a
// rebinding page can serve from. A post with no Origin passes only when it
// has no fetch metadata either: a browser that sends Sec-Fetch-Site also
// sends Origin on a POST, and a client that sends neither, such as curl,
// is not a page in a browser. Taking an IP address or localhost is safe
// only because the cross-origin check (SPEC 14.7) runs first and refuses a
// cross-site post from a page served there.
func (s *server) setupOriginAllowed(r *http.Request) bool {
	pub := s.cfg.PublicURL
	if pub == nil {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return r.Header.Get("Sec-Fetch-Site") == ""
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, strings.TrimSuffix(pub.Hostname(), ".")) || strings.EqualFold(host, "localhost") {
		return true
	}
	_, err = netip.ParseAddr(host)
	return err == nil
}

func (s *server) handleSignInForm(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "", s.signInPage(SignInPage{Next: returnPath(r.URL.Query().Get("next"))}))
}

// handleSignIn checks a local account (SPEC 12.4). It never says whether
// the username or the password was wrong.
func (s *server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.readForm(w, r) {
		return
	}
	// NFC, as every stored name is, so a decomposed spelling finds the same
	// user and the same failure count (SPEC 12.12).
	username := norm.NFC.String(strings.TrimSpace(r.PostFormValue("username")))
	password := r.PostFormValue("password")
	client := auth.ClientAddr(r, s.cfg.TrustedProxies)

	next := returnPath(r.PostFormValue("next"))
	pg := s.signInPage(SignInPage{Username: username, Next: next})
	if username == "" {
		pg.UsernameError = i18n.M("accounts.signin.username.missing")
	}
	if password == "" {
		pg.PasswordError = i18n.M("accounts.signin.password.missing")
	}
	if !pg.UsernameError.IsZero() || !pg.PasswordError.IsZero() {
		s.page(w, r, http.StatusBadRequest, "", pg)
		return
	}
	// Allow counts this attempt now, so parallel guesses cannot all pass
	// before any of them fails (SPEC 12.4).
	if ok, wait := s.limiter.Allow(username, client); !ok {
		s.log.Info("sign-in refused: too many failures", "client", client)
		telemetry.SigninRefused(telemetry.SigninRateLimited)
		retryAfter(w, wait)
		s.page(w, r, http.StatusTooManyRequests, "", s.signInPage(SignInPage{Username: username, Next: next, RateLimited: true, RetryAfter: wait}))
		return
	}

	u, found, err := s.store.UserByUsername(ctx, username)
	if err != nil {
		s.limiter.Release(username, client)
		s.fail(w, r, "look up user", err)
		return
	}
	// Header-created users have no password and cannot sign in here.
	if !found || u.PasswordHash == "" {
		if err := auth.VerifyDummy(password); errors.Is(err, auth.ErrBusy) {
			s.signInBusy(w, r, pg, client)
			return
		}
		s.signInFailed(w, r, pg, client)
		return
	}
	ok, needsRehash, err := auth.Verify(password, u.PasswordHash)
	if errors.Is(err, auth.ErrBusy) {
		s.signInBusy(w, r, pg, client)
		return
	}
	if err != nil {
		s.log.Error("stored password hash is unusable", "user_id", u.ID, "error", err)
	}
	if err != nil || !ok {
		s.signInFailed(w, r, pg, client)
		return
	}

	passwordChecked()
	// Only the right password learns that the account is blocked; the
	// attempt still counts in the limit (SPEC 12.4, 12.12).
	if u.Blocked {
		s.log.Info("sign-in refused: the user is blocked", "client", client)
		telemetry.SigninRefused(telemetry.SigninPassword)
		pg.PasswordError = i18n.M("users.blocked.signin")
		s.page(w, r, http.StatusForbidden, "", pg)
		return
	}
	rehash := ""
	if needsRehash {
		rehash = s.rehash(u.ID, password)
	}
	// The session, and the fresh hash, are stored only while the hash this
	// sign-in checked is still the user's: a password change that landed
	// meanwhile wins (SPEC 12.12).
	started, err := s.sessions.StartIf(ctx, w, func(ctx context.Context, tokenHash string, now time.Time) (bool, error) {
		return s.store.CreateSessionIfPassword(ctx, tokenHash, u.ID, u.PasswordHash, rehash, now)
	})
	if err != nil {
		s.fail(w, r, "start session", err)
		return
	}
	if !started {
		s.signInFailed(w, r, pg, client)
		return
	}
	s.limiter.Succeed(username, client)
	if next == "" {
		next = s.home()
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// signInFailed keeps the attempt Allow counted. The log names the client
// only: a mistyped password often lands in the username field.
func (s *server) signInFailed(w http.ResponseWriter, r *http.Request, pg SignInPage, client string) {
	s.log.Info("sign-in failed", "client", client)
	telemetry.SigninRefused(telemetry.SigninPassword)
	pg.PasswordError = i18n.M("accounts.signin.bad")
	s.page(w, r, http.StatusUnauthorized, "", pg)
}

// signInBusy answers when too many password checks are already running.
// No password was checked, so the attempt is given back to the limiter.
func (s *server) signInBusy(w http.ResponseWriter, r *http.Request, pg SignInPage, client string) {
	s.limiter.Release(pg.Username, client)
	s.log.Info("sign-in refused: busy", "client", client)
	telemetry.SigninRefused(telemetry.SigninBusy)
	pg.Busy = true
	w.Header().Set("Retry-After", "1")
	s.page(w, r, http.StatusServiceUnavailable, "", pg)
}

// rehash makes a fresh hash after a good sign-in with an older one, for
// the sign-in to store with its session. A failure is logged and gives "":
// the old hash still works.
func (s *server) rehash(userID int64, password string) string {
	hash, err := auth.Hash(password)
	if err != nil {
		s.log.Error("rehash password", "user_id", userID, "error", err)
		return ""
	}
	return hash
}

// passwordChecked runs once a sign-in or a password change has checked the
// password and before it stores anything. Tests replace it to land a
// password change in between.
var passwordChecked = func() {}

// handleSignOut ends the session, if there is one. Header users have none;
// the proxy decides whether they stay signed in.
func (s *server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	if err := s.sessions.End(r.Context(), w, r); err != nil {
		s.fail(w, r, "end session", err)
		return
	}
	http.Redirect(w, r, PathSignedOut, http.StatusSeeOther)
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxLoggedUsername {
		return s
	}
	return string([]rune(s)[:maxLoggedUsername])
}

// SignInMethods is which sign-in methods a page offers (SPEC 12.7). The
// zero value is the local-only page.
type SignInMethods struct {
	// OIDC offers single sign-on.
	OIDC bool
	// NoLocal is set when oidc is on and local is not, so password sign-in
	// is not offered.
	NoLocal bool
}

// OIDCPath is where the single sign-on button goes.
func (SignInMethods) OIDCPath() string { return PathOIDCStart }

// SignedOutPage confirms that sign-out ended the session (SPEC 12.8). It
// offers the sign-in methods that are on, as the sign-in page does.
type SignedOutPage struct {
	SignInMethods
}

// SignInPage is the local-account sign-in form (SPEC 12.3, 12.4).
type SignInPage struct {
	// Username refills the field after a failed attempt. The password is
	// never sent back.
	Username      string
	UsernameError i18n.Msg
	PasswordError i18n.Msg
	// Next is the page to return to after signing in; empty means home
	// (SPEC 14.17). It has already passed returnPath.
	Next string
	// RateLimited replaces the field errors with a message to wait
	// (SPEC 12.4). RetryAfter is how long; zero means unknown.
	RateLimited bool
	RetryAfter  time.Duration
	// Busy replaces the field errors with a message to try again shortly:
	// too many password checks were already running.
	Busy bool
	// The page then has no password form when NoLocal is set.
	SignInMethods
}

// SetupPage creates the first admin account on first run (SPEC 12.3).
type SetupPage struct {
	Username      string
	UsernameError i18n.Msg
	PasswordError i18n.Msg
	ConfirmError  i18n.Msg
	// MinPasswordLength, when above zero, is shown as a hint on the
	// password field.
	MinPasswordLength int
}

func (SignedOutPage) templateName() string { return "signedout" }

func (SignInPage) templateName() string { return "signin" }

func (SetupPage) templateName() string { return "setup" }

// signInMethods says which sign-in methods are on.
func (s *server) signInMethods() SignInMethods {
	return SignInMethods{OIDC: s.cfg.AuthOIDC, NoLocal: s.cfg.AuthOIDC && !s.cfg.AuthLocal}
}

func (s *server) signInPage(p SignInPage) SignInPage {
	p.SignInMethods = s.signInMethods()
	return p
}

func (s *server) signedOutPage() SignedOutPage {
	return SignedOutPage{s.signInMethods()}
}

func (p SignInPage) hasErrors() bool { return p.RateLimited || p.Busy || len(p.Problems()) > 0 }

func (p SetupPage) hasErrors() bool { return len(p.Problems()) > 0 }

// Problems lists the field errors in the order the fields appear.
func (p SignInPage) Problems() []Problem {
	if p.RateLimited || p.Busy {
		return nil
	}
	return problems(
		Problem{"username", p.UsernameError},
		Problem{"password", p.PasswordError},
	)
}

// RateLimitMessage says how long to wait before trying to sign in again.
func (p SignInPage) RateLimitMessage() i18n.Msg {
	if p.RetryAfter <= 0 {
		return i18n.M("accounts.signin.ratelimited.unknown")
	}
	m := int((p.RetryAfter + time.Minute - 1) / time.Minute)
	return i18n.M("accounts.signin.ratelimited.minutes", "count", m)
}

// Problems lists the field errors in the order the fields appear.
func (p SetupPage) Problems() []Problem {
	return problems(
		Problem{"username", p.UsernameError},
		Problem{"password", p.PasswordError},
		Problem{"confirm", p.ConfirmError},
	)
}

// PasswordDescribedBy lists the ids of the password field's hint and
// error, whichever are shown.
func (p SetupPage) PasswordDescribedBy() string {
	var ids []string
	if p.MinPasswordLength > 0 {
		ids = append(ids, "password-hint")
	}
	if !p.PasswordError.IsZero() {
		ids = append(ids, "password-error")
	}
	return strings.Join(ids, " ")
}
