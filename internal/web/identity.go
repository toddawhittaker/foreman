package web

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

type signedIn int

const (
	nobody signedIn = iota
	isSignedIn
	refused // a trusted proxy named a user Foreman will not admit
	// proxyWaiting: a trusted proxy named a user, but its headers were
	// ignored because the game networks are not yet known (SPEC 12.6).
	proxyWaiting
)

// proxyStreamLimit is how long a live stream signed in by trusted headers
// stays open. Its own headers never change, so only a reconnect through
// the proxy checks the user again (SPEC 12.5, 16.3).
const proxyStreamLimit = 5 * time.Minute

// signIn is whoIs's answer: who made a request, and how it was decided.
type signIn struct {
	user  store.User
	state signedIn
	// byProxy: trusted headers named the user.
	byProxy bool
	// gameHeaders: the request carried trusted headers from a peer that
	// may be a game, so they were ignored (SPEC 12.6).
	gameHeaders bool
}

// identify works out who made the request (SPEC 12.5, 12.8). Trusted
// headers come first and need no cookie, since the proxy vouches for every
// request. Otherwise the session cookie counts, when local or OIDC sign-in
// is on. A blocked user is never signed in (SPEC 12.12).
func (s *server) identify(r *http.Request) (store.User, signedIn, error) {
	who, err := s.whoIs(r, s.sessions.Lookup)
	return who.user, who.state, err
}

// whoIs is identify with the session check given.
func (s *server) whoIs(r *http.Request, session func(context.Context, *http.Request) (int64, bool, error)) (signIn, error) {
	ctx := r.Context()
	none := signIn{state: nobody}
	if s.cfg.AuthHeaders {
		fromGame, netsUnknown := s.fromGame(r)
		if fromGame {
			none.gameHeaders = s.hasHeaders(r)
			if netsUnknown && none.gameHeaders {
				none.state = proxyWaiting
			}
		} else {
			id := s.headers.Identify(r)
			switch id.Outcome {
			case auth.HeaderNotAllowed:
				return signIn{state: refused}, nil
			case auth.HeaderOK:
				name, problem := checkUsername(id.Username)
				if !problem.IsZero() {
					return signIn{state: refused}, nil
				}
				u, err := s.headerUser(ctx, name)
				if err != nil {
					return signIn{state: nobody}, err
				}
				if u.Blocked {
					return signIn{state: refused}, nil
				}
				return signIn{user: u, state: isSignedIn, byProxy: true}, nil
			}
		}
	}
	if !s.cfg.AuthLocal && !s.cfg.AuthOIDC {
		return none, nil
	}
	id, ok, err := session(ctx, r)
	if err != nil || !ok {
		return none, err
	}
	u, found, err := s.store.UserByID(ctx, id)
	if err != nil || !found {
		return none, err
	}
	// A block ends the user's sessions; this refuses one that a request
	// already in flight read before the block (SPEC 12.12).
	if u.Blocked {
		return none, nil
	}
	return signIn{user: u, state: isSignedIn, gameHeaders: none.gameHeaders}, nil
}

// hasHeaders reports whether the request carries trusted sign-in headers.
func (s *server) hasHeaders(r *http.Request) bool {
	return s.headers.Identify(r).Outcome != auth.HeaderNone
}

// GameSubnetter gives the address ranges of the networks a game can send
// from; known is false until they have been read (game.Controller).
type GameSubnetter interface {
	GameSubnets() (subnets []netip.Prefix, known bool)
}

// fromGame reports whether trusted headers must be ignored because the
// direct peer may be a game. A game is never the proxy, and with NET_RAW it
// can take any free address on its network, so every peer inside a game
// network's range is refused, as is every peer while those ranges are not
// yet known (SPEC 4.4, 12.6). Each range, and the unknown case, is logged
// once; header values never are. netsUnknown reports that the ranges are
// not yet known.
func (s *server) fromGame(r *http.Request) (fromGame, netsUnknown bool) {
	if s.gameNets == nil {
		return false, false
	}
	subnets, known := s.gameNets.GameSubnets()
	if !known {
		if _, seen := s.gameSeen.LoadOrStore("unknown", true); !seen {
			s.log.Warn("refused trusted-header sign-in: the game networks are not yet known")
		}
		return true, true
	}
	p, in := auth.PeerIn(r, subnets)
	if !in {
		return false, false
	}
	if _, seen := s.gameSeen.LoadOrStore(p.String(), true); !seen {
		s.log.Warn("refused trusted-header sign-in from a game network's address range", "range", p.String())
	}
	return true, false
}

// stillSignedIn is a live stream's check at each heartbeat (SPEC 12.8,
// 16.3). It never refreshes the session, since the user did not act, and
// it ends a stream signed in by trusted headers after proxyStreamLimit.
func (s *server) stillSignedIn(r *http.Request, opened time.Time) bool {
	who, err := s.whoIs(r, s.sessions.Check)
	if err != nil || who.state != isSignedIn {
		return false
	}
	return !who.byProxy || s.now().Sub(opened) < proxyStreamLimit
}

// AuditUserCreate records a new user, with how it was made as the detail:
// setup, headers or oidc (SPEC 12.9).
const AuditUserCreate = "user-create"

// headerUser finds the user a trusted proxy named, creating it on first
// sight with no password. The first user ever seen becomes the first admin.
func (s *server) headerUser(ctx context.Context, name string) (store.User, error) {
	u, found, err := s.store.UserByUsername(ctx, name)
	if err != nil || found {
		return u, err
	}
	now := s.now()
	u, err = s.store.CreateFirstAdmin(ctx, name, "", now)
	if errors.Is(err, store.ErrAdminExists) {
		u, err = s.store.CreateUser(ctx, name, "", now)
	}
	if errors.Is(err, store.ErrUsernameTaken) {
		// A concurrent request created the same user first.
		var ok bool
		if u, ok, err = s.store.UserByUsername(ctx, name); err == nil && !ok {
			err = errors.New("user vanished after a duplicate-name error")
		}
		return u, err
	}
	if err == nil {
		s.audit(ctx, actor(u), AuditUserCreate, "", "headers")
	}
	return u, err
}

// errOIDCNameTaken: the name the identity provider gave belongs to a user
// who signs in another way (SPEC 12.7).
var errOIDCNameTaken = errors.New("the name belongs to a user who signs in another way")

// errOIDCBadName: the identity provider gave no usable preferred_username.
var errOIDCBadName = errors.New("the identity provider gave no usable username")

// oidcUser finds the user an identity provider vouched for, by issuer and
// subject, never by name alone. On first sight it links a user of the same
// name only when that user has no password and no link, which is a user
// made by trusted headers; any other user of that name refuses the sign-in.
// Otherwise it creates the user, linked in the same insert (SPEC 12.7).
func (s *server) oidcUser(ctx context.Context, id auth.OIDCIdentity) (store.User, error) {
	u, found, err := s.store.UserByOIDC(ctx, id.Issuer, id.Subject)
	if err != nil || found {
		return u, err
	}
	name, problem := checkUsername(id.Username)
	if !problem.IsZero() {
		return store.User{}, errOIDCBadName
	}
	u, found, err = s.store.UserByUsername(ctx, name)
	if err != nil {
		return store.User{}, err
	}
	if !found {
		u, err = s.store.CreateOIDCUser(ctx, name, id.Issuer, id.Subject, s.now())
		if err == nil {
			s.audit(ctx, actor(u), AuditUserCreate, "", "oidc")
			return u, nil
		}
		if !errors.Is(err, store.ErrUsernameTaken) {
			return store.User{}, err
		}
		// A concurrent callback made this subject's user, or another
		// request took the name.
		if u, found, err := s.store.UserByOIDC(ctx, id.Issuer, id.Subject); err != nil || found {
			return u, err
		}
		if u, found, err = s.store.UserByUsername(ctx, name); err != nil {
			return store.User{}, err
		} else if !found {
			return store.User{}, errors.New("user vanished after a duplicate-name error")
		}
	}
	switch err := s.store.LinkOIDC(ctx, u.ID, id.Issuer, id.Subject); {
	case errors.Is(err, store.ErrNotLinkable):
		// A concurrent callback for the same subject may have linked it first.
		if u, found, err := s.store.UserByOIDC(ctx, id.Issuer, id.Subject); err != nil || found {
			return u, err
		}
		return store.User{}, errOIDCNameTaken
	case err != nil:
		return store.User{}, err
	}
	u.OIDCIssuer, u.OIDCSubject = id.Issuer, id.Subject
	return u, nil
}

// requireUser runs h for a signed-in user. Anyone else is sent to set up or
// sign in, or told to use the proxy when that is the only method.
func (s *server) requireUser(h func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, err := s.whoIs(r, s.sessions.Lookup)
		if err != nil {
			s.fail(w, r, "identify user", err)
			return
		}
		u, state := who.user, who.state
		// Trusted headers from a game network never sign in (SPEC 12.6).
		// Counted here, not in whoIs, which may run more than once for one
		// request; every protected route passes here once (SPEC 24.6).
		if who.gameHeaders {
			telemetry.SigninRefused(telemetry.SigninHeaderNetwork)
		}
		switch {
		case state == isSignedIn:
			h(w, r.WithContext(withUser(r.Context(), u)), u)
		case state == refused:
			s.page(w, r, http.StatusForbidden, "", ErrorPage{
				Status: http.StatusForbidden,
				Detail: i18n.M("accounts.proxy.refused"),
			})
		case state == proxyWaiting:
			detail := i18n.M("accounts.proxy.waiting")
			if s.cfg.AuthLocal {
				detail = i18n.M("accounts.proxy.waiting_local", "path", PathSignIn)
			}
			s.page(w, r, http.StatusForbidden, "", ErrorPage{Status: http.StatusForbidden, Detail: detail})
		case s.cfg.AuthLocal || s.cfg.AuthOIDC:
			s.redirectToSignIn(w, r)
		default:
			s.page(w, r, http.StatusForbidden, "", ErrorPage{
				Status: http.StatusForbidden,
				Detail: i18n.M("accounts.proxy.missing"),
			})
		}
	}
}

// redirectToSignIn sends an anonymous visitor to setup while no account
// exists and local sign-in is on, and to sign-in otherwise, which returns
// to the page they asked for (SPEC 12.3, 14.17).
func (s *server) redirectToSignIn(w http.ResponseWriter, r *http.Request) {
	to := signInURL(r)
	if s.cfg.AuthLocal {
		has, err := s.store.HasUsers(r.Context())
		if err != nil {
			s.fail(w, r, "check for users", err)
			return
		}
		if !has {
			to = PathSetup
		}
	}
	goOn(w, r, to)
}
