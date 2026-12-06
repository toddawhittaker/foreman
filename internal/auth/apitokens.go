package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/toddawhittaker/foreman/internal/store"
)

// API token rules (SPEC 12.10, 14.19).
const (
	// TokenPrefix starts every secret, so a leaked one is easy to spot.
	TokenPrefix = "fmn_"
	// TokenPeriod is how long a token works after creation or renewal.
	TokenPeriod = 30 * 24 * time.Hour
	// TokenWarnBefore is when the banner and the first reminder start.
	TokenWarnBefore = 5 * 24 * time.Hour
	// TokenLastWarnBefore is when the second reminder is due.
	TokenLastWarnBefore = 24 * time.Hour
	// TokenNameMax is the longest name, in characters.
	TokenNameMax = 32

	tokenSecretLen = len(TokenPrefix) + 43 // 32 bytes in unpadded base64url
)

// Token scopes (SPEC 12.10). Read, operate and admin each include the one
// before. Metrics stands outside them: it allows only GET /metrics,
// includes none of them, and none of them includes it.
const (
	ScopeRead    = "read"
	ScopeOperate = "operate"
	ScopeAdmin   = "admin"
	ScopeMetrics = "metrics"
)

var scopeRank = map[string]int{ScopeRead: 1, ScopeOperate: 2, ScopeAdmin: 3}

// ValidScope reports whether scope is one a token may have: read, operate,
// admin or metrics.
func ValidScope(scope string) bool { return scopeRank[scope] > 0 || scope == ScopeMetrics }

// roleMaxScope is the widest scope a user of each role may use. v1 has
// only the admin role (SPEC 12.1); a role missing here allows nothing.
var roleMaxScope = map[string]string{"admin": ScopeAdmin}

// capScope returns the narrower of a token's scope and the widest its
// owner's role allows, or "" when either allows nothing, so a token never
// does more than its owner may do now (SPEC 12.10). The metrics read is a
// subset of what read allows, so any role that may read may use it.
func capScope(scope, role string) string {
	widest := roleMaxScope[role]
	if !ValidScope(scope) || scopeRank[widest] == 0 {
		return ""
	}
	if scope == ScopeMetrics {
		return scope
	}
	if scopeRank[scope] > scopeRank[widest] {
		return widest
	}
	return scope
}

// ScopeIncludes reports whether a token of scope have may do what scope
// need allows. An unknown scope includes nothing, and metrics includes only
// itself (SPEC 12.10).
func ScopeIncludes(have, need string) bool {
	if have == ScopeMetrics || need == ScopeMetrics {
		return have == need
	}
	h, n := scopeRank[have], scopeRank[need]
	return h > 0 && n > 0 && h >= n
}

// TokenState is worked out from a token's fields, never stored.
type TokenState int

// The states of SPEC 12.10.
const (
	TokenWorking TokenState = iota
	TokenExpired
	TokenRevoked
)

// Errors from Check. Each names why the token was refused (SPEC 14.19).
var (
	ErrTokenUnknown = errors.New("auth: unknown API token")
	ErrTokenExpired = errors.New("auth: API token expired")
	ErrTokenRevoked = errors.New("auth: API token revoked")
)

// Errors from Create.
var (
	ErrTokenName  = errors.New("auth: token name must be 1 to 32 letters, digits, spaces, dots, underscores or hyphens")
	ErrTokenScope = errors.New("auth: unknown token scope")
)

// ErrTokenNotRenewable is Renew's answer for a token that never expires
// (SPEC 12.10).
var ErrTokenNotRenewable = errors.New("auth: this API token never expires and cannot be renewed")

// APITokenStore is the storage the token manager needs. *store.Store
// satisfies it.
type APITokenStore interface {
	CreateAPIToken(ctx context.Context, userID int64, name, scope, secretHash string, now time.Time) (store.APIToken, error)
	APIToken(ctx context.Context, id int64) (store.APIToken, error)
	APITokenByHash(ctx context.Context, secretHash string) (store.APIToken, bool, error)
	RenewAPIToken(ctx context.Context, id, ownerID int64, now time.Time) (store.APIToken, error)
	RevokeAPIToken(ctx context.Context, id int64, now time.Time) (store.APIToken, error)
	ListAPITokens(ctx context.Context) ([]store.APIToken, error)
	APITokensOf(ctx context.Context, userID int64) ([]store.APIToken, error)
	APITokensStartedBy(ctx context.Context, userID int64, cutoff time.Time) ([]store.APIToken, error)
	APITokensDueReminder(ctx context.Context, notBefore, first, second time.Time) ([]store.APIToken, error)
	SetAPITokenReminded(ctx context.Context, id int64, periodStart time.Time, n int) error
	TouchAPIToken(ctx context.Context, id int64, now time.Time) error
}

// APITokens creates, checks, renews and revokes API tokens (SPEC 12.10).
// Only a secret's SHA-256 is stored.
type APITokens struct {
	store APITokenStore
	now   func() time.Time
}

// NewAPITokens builds the token manager.
func NewAPITokens(s APITokenStore, now func() time.Time) *APITokens {
	return &APITokens{store: s, now: now}
}

// NeverExpires reports whether the token has no period: a metrics token
// stays Valid until revoked, gets no reminder or banner, and cannot be
// renewed. It follows from the scope; nothing stores it (SPEC 12.10).
func NeverExpires(t store.APIToken) bool { return t.Scope == ScopeMetrics }

// ExpiresAt is when the token's current period ends, or the zero time for a
// token that never expires.
func ExpiresAt(t store.APIToken) time.Time {
	if NeverExpires(t) {
		return time.Time{}
	}
	return t.PeriodStart.Add(TokenPeriod)
}

// State works out the token's state at now.
func State(t store.APIToken, now time.Time) TokenState {
	switch {
	case !t.RevokedAt.IsZero():
		return TokenRevoked
	case NeverExpires(t):
		return TokenWorking
	case !now.Before(ExpiresAt(t)):
		return TokenExpired
	default:
		return TokenWorking
	}
}

// CleanTokenName trims surrounding spaces and checks the name rule. The
// rule refines SPEC 12.10's "letters, digits" to Unicode letters and
// digits, so brackets stay out of the chat prefix "[name]".
func CleanTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	if !utf8.ValidString(name) || n < 1 || n > TokenNameMax {
		return "", ErrTokenName
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-", r) {
			return "", ErrTokenName
		}
	}
	return name, nil
}

// Create makes a token for the user and returns its secret, which is never
// available again. A name the owner already uses is store.ErrTokenNameTaken.
func (m *APITokens) Create(ctx context.Context, userID int64, name, scope string) (secret string, _ store.APIToken, _ error) {
	name, err := CleanTokenName(name)
	if err != nil {
		return "", store.APIToken{}, err
	}
	if !ValidScope(scope) {
		return "", store.APIToken{}, ErrTokenScope
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", store.APIToken{}, fmt.Errorf("auth: read random token secret: %w", err)
	}
	secret = TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	t, err := m.store.CreateAPIToken(ctx, userID, name, scope, hashToken(secret), m.now())
	if err != nil {
		return "", store.APIToken{}, err
	}
	return secret, t, nil
}

// parseSecret reports whether s has the secret's exact shape, so malformed
// input is refused without a database lookup.
func parseSecret(s string) bool {
	if len(s) != tokenSecretLen || !strings.HasPrefix(s, TokenPrefix) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s[len(TokenPrefix):])
	return err == nil && len(raw) == tokenBytes
}

// Check returns the token for a secret, with its owner's name in Owner and
// its scope capped at what the owner's current role allows (SPEC 12.10). A
// malformed or unknown secret, or a token whose owner is gone or whose
// role allows nothing, or whose owner is blocked (SPEC 12.12), is
// ErrTokenUnknown; an expired or revoked token is
// ErrTokenExpired or ErrTokenRevoked. A working token's last use is
// recorded, at most once a minute. Any other error means the store failed.
func (m *APITokens) Check(ctx context.Context, secret string) (store.APIToken, error) {
	if !parseSecret(secret) {
		return store.APIToken{}, ErrTokenUnknown
	}
	t, found, err := m.store.APITokenByHash(ctx, hashToken(secret))
	if err != nil {
		return store.APIToken{}, fmt.Errorf("auth: look up API token: %w", err)
	}
	if !found || t.OwnerBlocked {
		return store.APIToken{}, ErrTokenUnknown
	}
	now := m.now()
	switch State(t, now) {
	case TokenRevoked:
		return store.APIToken{}, ErrTokenRevoked
	case TokenExpired:
		return store.APIToken{}, ErrTokenExpired
	}
	t.Scope = capScope(t.Scope, t.OwnerRole)
	if t.Scope == "" {
		return store.APIToken{}, ErrTokenUnknown
	}
	if t.LastUsedAt.IsZero() || now.Sub(t.LastUsedAt) >= touchEvery {
		if err := m.store.TouchAPIToken(ctx, t.ID, now); err != nil {
			return store.APIToken{}, fmt.Errorf("auth: touch API token: %w", err)
		}
		t.LastUsedAt = now.UTC().Truncate(time.Second)
	}
	return t, nil
}

// Recheck reads a token again by its id and says whether it still works:
// nil, ErrTokenExpired or ErrTokenRevoked, and ErrTokenUnknown when it is
// gone or its owner is blocked. It records no use. A request calls it once
// its body is in, so a revoke or a block made while the body was on its
// way still counts (SPEC 12.10, 12.12).
func (m *APITokens) Recheck(ctx context.Context, id int64) error {
	t, err := m.store.APIToken(ctx, id)
	if errors.Is(err, store.ErrTokenNotFound) {
		return ErrTokenUnknown
	}
	if err != nil {
		return fmt.Errorf("auth: look up API token: %w", err)
	}
	if t.OwnerBlocked {
		return ErrTokenUnknown
	}
	switch State(t, m.now()) {
	case TokenRevoked:
		return ErrTokenRevoked
	case TokenExpired:
		return ErrTokenExpired
	}
	return nil
}

// Get returns the token with this id, or store.ErrTokenNotFound.
func (m *APITokens) Get(ctx context.Context, id int64) (store.APIToken, error) {
	return m.store.APIToken(ctx, id)
}

// Renew starts a new 30-day period for the owner's token, keeping its
// secret. Another user's token is store.ErrTokenNotFound and a revoked one
// store.ErrTokenRevoked, and a working token that never expires
// ErrTokenNotRenewable. The caller must be signed in through a browser,
// never through a token (SPEC 12.10).
func (m *APITokens) Renew(ctx context.Context, id, ownerID int64) (store.APIToken, error) {
	t, err := m.store.APIToken(ctx, id)
	if err != nil {
		return store.APIToken{}, err
	}
	// A scope is fixed for the token's life, so this cannot race a change.
	if t.UserID == ownerID && t.RevokedAt.IsZero() && NeverExpires(t) {
		return store.APIToken{}, ErrTokenNotRenewable
	}
	return m.store.RenewAPIToken(ctx, id, ownerID, m.now())
}

// Revoke ends a token for good and returns it. The caller checks that the
// user is its owner or an admin.
func (m *APITokens) Revoke(ctx context.Context, id int64) (store.APIToken, error) {
	return m.store.RevokeAPIToken(ctx, id, m.now())
}

// List returns every token, never with its secret or hash.
func (m *APITokens) List(ctx context.Context) ([]store.APIToken, error) {
	return m.store.ListAPITokens(ctx)
}

// OwnedBy returns one user's tokens, revoked ones too, never with a secret.
func (m *APITokens) OwnedBy(ctx context.Context, userID int64) ([]store.APIToken, error) {
	return m.store.APITokensOf(ctx, userID)
}

// Expiring returns the user's tokens that expire within 5 days or have
// expired and are not revoked, soonest first: the banner's lines. A token
// that never expires is never on it.
func (m *APITokens) Expiring(ctx context.Context, userID int64) ([]store.APIToken, error) {
	ts, err := m.store.APITokensStartedBy(ctx, userID, m.now().Add(TokenWarnBefore-TokenPeriod))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ts, NeverExpires), nil
}

// Reminder is a token-expiring reminder that is due: N is 1 for the 5-day
// reminder and 2 for the 1-day one.
type Reminder struct {
	Token store.APIToken
	N     int
}

// DueReminders returns the reminders to send now. A working token owed both
// gets only the later one; an expired or revoked token, or one that never
// expires, gets none.
func (m *APITokens) DueReminders(ctx context.Context) ([]Reminder, error) {
	now := m.now()
	ts, err := m.store.APITokensDueReminder(ctx,
		now.Add(-TokenPeriod), now.Add(TokenWarnBefore-TokenPeriod), now.Add(TokenLastWarnBefore-TokenPeriod))
	if err != nil {
		return nil, err
	}
	out := make([]Reminder, 0, len(ts))
	for _, t := range ts {
		if NeverExpires(t) {
			continue
		}
		n := 1
		if !now.Before(ExpiresAt(t).Add(-TokenLastWarnBefore)) {
			n = 2
		}
		out = append(out, Reminder{Token: t, N: n})
	}
	return out, nil
}

// MarkReminded records that r was sent. A token renewed since r was read
// is left alone.
func (m *APITokens) MarkReminded(ctx context.Context, r Reminder) error {
	return m.store.SetAPITokenReminded(ctx, r.Token.ID, r.Token.PeriodStart, r.N)
}
