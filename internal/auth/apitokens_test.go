package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/store"
)

const day = 24 * time.Hour

func newTokens(t *testing.T) (*APITokens, *store.Store, *fakeClock, int64) {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	clk := newClock()
	u, err := s.CreateUser(ctx, "ann", "h", clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	return NewAPITokens(s, clk.Now), s, clk, u.ID
}

var secretShape = regexp.MustCompile(`^fmn_[A-Za-z0-9_-]{43}$`)

func TestCreateReturnsSecretOnceAndStoresHash(t *testing.T) {
	m, _, _, ann := newTokens(t)
	ctx := context.Background()
	secret, tok, err := m.Create(ctx, ann, "  Claude Code ", ScopeOperate)
	if err != nil {
		t.Fatal(err)
	}
	if !secretShape.MatchString(secret) {
		t.Errorf("secret %q has the wrong shape", secret)
	}
	if tok.Name != "Claude Code" || tok.Scope != ScopeOperate || tok.Owner != "ann" {
		t.Errorf("token %+v", tok)
	}
	got, err := m.Check(ctx, secret)
	if err != nil || got.ID != tok.ID {
		t.Fatalf("check: %+v %v", got, err)
	}
	other, _, _ := m.Create(ctx, ann, "two", ScopeRead)
	if other == secret {
		t.Error("two tokens share a secret")
	}
}

func TestCreateRefusesBadNameAndScope(t *testing.T) {
	m, _, _, ann := newTokens(t)
	ctx := context.Background()
	for _, name := range []string{"", "   ", strings.Repeat("a", 33), "[x]", "a=b", "tab\tname", "a/b"} {
		if _, _, err := m.Create(ctx, ann, name, ScopeRead); !errors.Is(err, ErrTokenName) {
			t.Errorf("name %q: err = %v, want ErrTokenName", name, err)
		}
	}
	for _, name := range []string{"Claude", "my-bot_2.0", "Ünïcødé ボット", strings.Repeat("é", 32)} {
		if _, _, err := m.Create(ctx, ann, name, ScopeRead); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	if _, _, err := m.Create(ctx, ann, "s", "root"); !errors.Is(err, ErrTokenScope) {
		t.Errorf("bad scope: err = %v", err)
	}
	if _, _, err := m.Create(ctx, ann, "claude", ScopeRead); !errors.Is(err, store.ErrTokenNameTaken) {
		t.Errorf("taken name: err = %v", err)
	}
}

// lookupFails is a store whose lookup must never run.
type lookupFails struct {
	APITokenStore
	t *testing.T
}

func (l lookupFails) APITokenByHash(context.Context, string) (store.APIToken, bool, error) {
	l.t.Fatal("a malformed secret reached the database (SPEC 14.19)")
	return store.APIToken{}, false, nil
}

func TestCheckRefusesMalformedWithoutLookup(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	secret, _, _ := m.Create(context.Background(), ann, "c", ScopeRead)
	stub := NewAPITokens(lookupFails{t: t}, clk.Now)
	for _, bad := range []string{
		"", "fmn_", secret[4:], "xyz_" + secret[4:], secret + "A", secret[:len(secret)-1],
		"fmn_" + strings.Repeat("=", 43), "fmn_" + strings.Repeat("A", 42) + "B", // last char has stray bits
	} {
		if _, err := stub.Check(context.Background(), bad); !errors.Is(err, ErrTokenUnknown) {
			t.Errorf("Check(%q) err = %v, want ErrTokenUnknown", bad, err)
		}
	}
}

func TestCheckRefusesWellFormedUnknown(t *testing.T) {
	m, _, _, _ := newTokens(t)
	if _, err := m.Check(context.Background(), "fmn_"+strings.Repeat("A", 43)); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("err = %v, want ErrTokenUnknown", err)
	}
}

// SPEC 12.10: only the secret's SHA-256, as lowercase hex, is stored.
func TestStoredHashIsTheSecretsSHA256(t *testing.T) {
	m, s, _, ann := newTokens(t)
	ctx := context.Background()
	secret, tok, _ := m.Create(ctx, ann, "c", ScopeRead)
	sum := sha256.Sum256([]byte(secret))
	got, found, err := s.APITokenByHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil || !found || got.ID != tok.ID {
		t.Errorf("lookup by the lowercase hex SHA-256: %+v found=%v err=%v", got, found, err)
	}
	if _, found, _ := s.APITokenByHash(ctx, secret); found {
		t.Error("the secret itself is stored")
	}
}

func TestStateExpiryRenewAndRevoke(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	secret, tok, _ := m.Create(ctx, ann, "c", ScopeRead)
	clk.Advance(TokenPeriod - time.Second)
	if _, err := m.Check(ctx, secret); err != nil {
		t.Errorf("a second before expiry: %v", err)
	}
	clk.Advance(time.Second)
	if _, err := m.Check(ctx, secret); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("at expiry: err = %v, want ErrTokenExpired", err)
	}
	// Expired tokens stay renewable however long ago they expired.
	clk.Advance(400 * day)
	if _, err := m.Renew(ctx, tok.ID, ann+1); !errors.Is(err, store.ErrTokenNotFound) {
		t.Errorf("renew by another: err = %v", err)
	}
	renewed, err := m.Renew(ctx, tok.ID, ann)
	if err != nil || State(renewed, clk.Now()) != TokenWorking {
		t.Fatalf("renew: %+v %v", renewed, err)
	}
	if got, want := ExpiresAt(renewed), clk.Now().Add(30*day); !got.Equal(want) {
		t.Errorf("renewed token expires %v, want %v", got, want)
	}
	if _, err := m.Check(ctx, secret); err != nil {
		t.Errorf("the same secret works after renewal: %v", err)
	}
	revoked, err := m.Revoke(ctx, tok.ID)
	if err != nil || State(revoked, clk.Now()) != TokenRevoked {
		t.Fatalf("revoke: %+v %v", revoked, err)
	}
	if _, err := m.Check(ctx, secret); !errors.Is(err, ErrTokenRevoked) {
		t.Errorf("after revoke: err = %v", err)
	}
	if _, err := m.Renew(ctx, tok.ID, ann); !errors.Is(err, store.ErrTokenRevoked) {
		t.Errorf("renew revoked: err = %v", err)
	}
}

func TestCheckTouchesLastUse(t *testing.T) {
	m, s, clk, ann := newTokens(t)
	ctx := context.Background()
	secret, tok, _ := m.Create(ctx, ann, "c", ScopeRead)
	start := clk.Now()
	_, _ = m.Check(ctx, secret)
	clk.Advance(30 * time.Second)
	_, _ = m.Check(ctx, secret)
	got, _ := s.APIToken(ctx, tok.ID)
	if !got.LastUsedAt.Equal(start) {
		t.Errorf("last used %v, want %v", got.LastUsedAt, start)
	}
}

func TestExpiringForTheBanner(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	_, old, _ := m.Create(ctx, ann, "old", ScopeRead)
	clk.Advance(day)
	_, _, _ = m.Create(ctx, ann, "new", ScopeRead)
	clk.Advance(TokenPeriod - TokenWarnBefore - day)
	got, err := m.Expiring(ctx, ann)
	if err != nil || len(got) != 1 || got[0].ID != old.ID {
		t.Errorf("at 25 days: %+v %v", got, err)
	}
	clk.Advance(100 * day)
	if got, _ := m.Expiring(ctx, ann); len(got) != 2 {
		t.Errorf("expired tokens stay on the banner: %+v", got)
	}
}

func TestDueReminders(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	_, tok, _ := m.Create(ctx, ann, "c", ScopeRead)
	clk.Advance(TokenPeriod - TokenWarnBefore - time.Second)
	if due, _ := m.DueReminders(ctx); len(due) != 0 {
		t.Errorf("before 5 days: %+v", due)
	}
	clk.Advance(time.Second)
	due, err := m.DueReminders(ctx)
	if err != nil || len(due) != 1 || due[0].N != 1 || due[0].Token.ID != tok.ID {
		t.Fatalf("at 5 days: %+v %v", due, err)
	}
	if err := m.MarkReminded(ctx, due[0]); err != nil {
		t.Fatal(err)
	}
	if due, _ := m.DueReminders(ctx); len(due) != 0 {
		t.Errorf("sent twice: %+v", due)
	}
	clk.Advance(TokenWarnBefore - TokenLastWarnBefore)
	due, _ = m.DueReminders(ctx)
	if len(due) != 1 || due[0].N != 2 {
		t.Fatalf("at 1 day: %+v", due)
	}
	_ = m.MarkReminded(ctx, due[0])
	clk.Advance(TokenLastWarnBefore)
	if due, _ := m.DueReminders(ctx); len(due) != 0 {
		t.Errorf("expired: %+v", due)
	}
}

func TestDueRemindersSkipsToTheLaterOne(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	_, _, _ = m.Create(ctx, ann, "c", ScopeRead)
	clk.Advance(TokenPeriod - time.Hour) // Foreman was down for both
	due, _ := m.DueReminders(ctx)
	if len(due) != 1 || due[0].N != 2 {
		t.Fatalf("got %+v, want only the 1-day reminder", due)
	}
	_ = m.MarkReminded(ctx, due[0])
	if due, _ := m.DueReminders(ctx); len(due) != 0 {
		t.Errorf("the 5-day one came after: %+v", due)
	}
}

func TestScopeIncludes(t *testing.T) {
	cases := []struct {
		have, need string
		want       bool
	}{
		{ScopeAdmin, ScopeOperate, true},
		{ScopeOperate, ScopeRead, true},
		{ScopeRead, ScopeRead, true},
		{ScopeRead, ScopeOperate, false},
		{ScopeOperate, ScopeAdmin, false},
		{"", "", false},
		{"root", ScopeRead, false},
		// SPEC 12.10: metrics stands outside the ladder.
		{ScopeMetrics, ScopeMetrics, true},
		{ScopeMetrics, ScopeRead, false},
		{ScopeAdmin, ScopeMetrics, false},
		{ScopeRead, ScopeMetrics, false},
	}
	for _, c := range cases {
		if got := ScopeIncludes(c.have, c.need); got != c.want {
			t.Errorf("ScopeIncludes(%q, %q) = %v", c.have, c.need, got)
		}
	}
}

// SPEC 12.10: Recheck follows the token's state by id, without a secret.
func TestRecheckFollowsState(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	_, tok, _ := m.Create(ctx, ann, "c", ScopeRead)
	if err := m.Recheck(ctx, tok.ID); err != nil {
		t.Errorf("working: %v", err)
	}
	if err := m.Recheck(ctx, tok.ID+100); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("unknown id: err = %v", err)
	}
	clk.Advance(TokenPeriod)
	if err := m.Recheck(ctx, tok.ID); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("expired: err = %v", err)
	}
	if _, err := m.Renew(ctx, tok.ID, ann); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Revoke(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Recheck(ctx, tok.ID); !errors.Is(err, ErrTokenRevoked) {
		t.Errorf("revoked: err = %v", err)
	}
}

func TestOwnedByListsOnlyTheUsersTokens(t *testing.T) {
	m, s, _, ann := newTokens(t)
	ctx := context.Background()
	bob, err := s.CreateUser(ctx, "bob", "h", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, mine, _ := m.Create(ctx, ann, "mine", ScopeRead)
	_, _, _ = m.Create(ctx, bob.ID, "theirs", ScopeRead)
	got, err := m.OwnedBy(ctx, ann)
	if err != nil || len(got) != 1 || got[0].ID != mine.ID {
		t.Errorf("owned by ann: %+v %v", got, err)
	}
	if one, err := m.Get(ctx, mine.ID); err != nil || one.ID != mine.ID {
		t.Errorf("get: %+v %v", one, err)
	}
	if _, err := m.Get(ctx, mine.ID+100); !errors.Is(err, store.ErrTokenNotFound) {
		t.Errorf("get unknown: err = %v", err)
	}
}

// ownerAs is a real store whose token lookup answers with a chosen owner
// role, or no token, so a role the v1 schema cannot hold can be tried
// (SPEC 12.1).
type ownerAs struct {
	*store.Store
	role  string
	found bool
}

func (o ownerAs) APITokenByHash(ctx context.Context, hash string) (store.APIToken, bool, error) {
	t, found, err := o.Store.APITokenByHash(ctx, hash)
	if !o.found {
		return store.APIToken{}, false, err
	}
	t.OwnerRole = o.role
	return t, found, err
}

// SPEC 12.10: a token never does more than its owner may do at the time of
// the call. A role that allows less caps the token's scope.
func TestCheckCapsScopeAtOwnersRole(t *testing.T) {
	roleMaxScope["viewer"] = ScopeRead
	t.Cleanup(func() { delete(roleMaxScope, "viewer") })
	m, s, clk, ann := newTokens(t)
	ctx := context.Background()
	secret, _, _ := m.Create(ctx, ann, "c", ScopeAdmin)
	if got, err := m.Check(ctx, secret); err != nil || got.Scope != ScopeAdmin {
		t.Fatalf("an admin's admin token: %+v %v", got, err)
	}
	demoted := NewAPITokens(ownerAs{Store: s, role: "viewer", found: true}, clk.Now)
	if got, err := demoted.Check(ctx, secret); err != nil || got.Scope != ScopeRead {
		t.Errorf("a viewer's admin token: scope %q err %v, want read", got.Scope, err)
	}
	unknown := NewAPITokens(ownerAs{Store: s, role: "nobody", found: true}, clk.Now)
	if _, err := unknown.Check(ctx, secret); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("an owner whose role allows nothing: err = %v, want ErrTokenUnknown", err)
	}
	gone := NewAPITokens(ownerAs{Store: s}, clk.Now)
	if _, err := gone.Check(ctx, secret); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("an owner who is gone: err = %v, want ErrTokenUnknown", err)
	}
}

func TestCapScope(t *testing.T) {
	roleMaxScope["viewer"] = ScopeRead
	t.Cleanup(func() { delete(roleMaxScope, "viewer") })
	for _, c := range []struct{ scope, role, want string }{
		{ScopeAdmin, "admin", ScopeAdmin},
		{ScopeOperate, "admin", ScopeOperate},
		{ScopeRead, "admin", ScopeRead},
		{ScopeAdmin, "viewer", ScopeRead},
		{ScopeRead, "viewer", ScopeRead},
		{ScopeAdmin, "", ""},
		{"bogus", "admin", ""},
		{ScopeMetrics, "admin", ScopeMetrics},
		{ScopeMetrics, "viewer", ScopeMetrics},
		{ScopeMetrics, "", ""},
	} {
		if got := capScope(c.scope, c.role); got != c.want {
			t.Errorf("capScope(%q, %q) = %q, want %q", c.scope, c.role, got, c.want)
		}
	}
}

// SPEC 12.10, Period: a metrics token never expires. It stays Valid until
// revoked, has no reminder or banner, and cannot be renewed.
func TestMetricsTokenNeverExpires(t *testing.T) {
	m, _, clk, ann := newTokens(t)
	ctx := context.Background()
	secret, tok, err := m.Create(ctx, ann, "Prometheus", ScopeMetrics)
	if err != nil {
		t.Fatal(err)
	}
	if !NeverExpires(tok) || !ExpiresAt(tok).IsZero() {
		t.Errorf("NeverExpires = %v, ExpiresAt = %v", NeverExpires(tok), ExpiresAt(tok))
	}
	_, read, _ := m.Create(ctx, ann, "c", ScopeRead)
	if NeverExpires(read) {
		t.Error("a read token never expires")
	}
	for _, at := range []time.Duration{TokenPeriod - TokenWarnBefore, TokenPeriod - time.Hour, TokenPeriod, 400 * day} {
		clk.Advance(at - clk.Now().Sub(tok.CreatedAt))
		got, err := m.Check(ctx, secret)
		if err != nil || got.Scope != ScopeMetrics {
			t.Errorf("after %v: %+v %v", at, got, err)
		}
		if State(tok, clk.Now()) != TokenWorking {
			t.Errorf("after %v: state %v", at, State(tok, clk.Now()))
		}
		if err := m.Recheck(ctx, tok.ID); err != nil {
			t.Errorf("recheck after %v: %v", at, err)
		}
		exp, err := m.Expiring(ctx, ann)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range exp {
			if e.ID == tok.ID {
				t.Errorf("after %v: the metrics token is on the banner", at)
			}
		}
		due, err := m.DueReminders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range due {
			if r.Token.ID == tok.ID {
				t.Errorf("after %v: a reminder is due for the metrics token", at)
			}
		}
	}
	if _, err := m.Renew(ctx, tok.ID, ann); !errors.Is(err, ErrTokenNotRenewable) {
		t.Errorf("renew: err = %v, want ErrTokenNotRenewable", err)
	}
	if _, err := m.Renew(ctx, tok.ID, ann+1); !errors.Is(err, store.ErrTokenNotFound) {
		t.Errorf("renew by another: err = %v, want store.ErrTokenNotFound", err)
	}
	if got, _ := m.Get(ctx, tok.ID); !got.PeriodStart.Equal(tok.PeriodStart) {
		t.Errorf("a refused renewal moved the period to %v", got.PeriodStart)
	}
	if _, err := m.Revoke(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Check(ctx, secret); !errors.Is(err, ErrTokenRevoked) {
		t.Errorf("after revoke: err = %v", err)
	}
	if _, err := m.Renew(ctx, tok.ID, ann); !errors.Is(err, store.ErrTokenRevoked) {
		t.Errorf("renew revoked: err = %v, want store.ErrTokenRevoked", err)
	}
}

// SPEC 12.12: a blocked owner's tokens are refused by Check and Recheck,
// and work again once the owner is unblocked.
func TestBlockedOwnersTokensRefused(t *testing.T) {
	m, s, clk, ann := newTokens(t)
	ctx := context.Background()
	admin, err := s.CreateUser(ctx, "admin", "h", clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	secret, tok, err := m.Create(ctx, ann, "Claude", ScopeAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockUser(ctx, ann, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Check(ctx, secret); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("Check while blocked: %v", err)
	}
	if err := m.Recheck(ctx, tok.ID); !errors.Is(err, ErrTokenUnknown) {
		t.Errorf("Recheck while blocked: %v", err)
	}
	if _, err := s.UnblockUser(ctx, ann, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Check(ctx, secret); err != nil {
		t.Errorf("Check after the unblock: %v", err)
	}
}
