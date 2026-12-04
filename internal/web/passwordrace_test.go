package web

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"

	"golang.org/x/crypto/argon2"

	"github.com/toddawhittaker/foreman/internal/auth"
)

// landBetween makes land run once, after the next password check and
// before the request stores anything, as a concurrent request would.
func landBetween(t *testing.T, land func()) {
	t.Helper()
	old := passwordChecked
	passwordChecked = func() {
		passwordChecked = old
		land()
	}
	t.Cleanup(func() { passwordChecked = old })
}

// weakHash is testPassword under argon2 settings below the current ones,
// so a sign-in with it rehashes.
func weakHash() string {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(testPassword), salt, 1, 8, 1, 32)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=8,t=1,p=1$%s$%s", argon2.Version, b64.EncodeToString(salt), b64.EncodeToString(key))
}

// SPEC 12.12: a password reset that lands while a sign-in with the old
// password is between its check and its session leaves that sign-in with
// no session, and the sign-in's rehash cannot put the old password back.
// Both a current hash and one due a rehash.
func TestSignInRacingAPasswordResetGetsNoSession(t *testing.T) {
	for name, old := range map[string]func() string{
		"current": func() string { h, _ := auth.Hash(testPassword); return h },
		"legacy":  weakHash,
	} {
		t.Run(name, func(t *testing.T) {
			hn := newHarness(t, nil)
			ctx := context.Background()
			u, err := hn.store.CreateUser(ctx, "alice", old(), hn.clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			rotated, err := auth.Hash(newPassword)
			if err != nil {
				t.Fatal(err)
			}
			landBetween(t, func() {
				if err := hn.store.SetPasswordEndSessions(ctx, u.ID, rotated); err != nil {
					t.Error(err)
				}
			})
			rec := hn.post(PathSignIn, signInForm("alice", testPassword))
			if rec.Code == http.StatusSeeOther || sessionCookie(rec) != nil {
				t.Fatalf("the stale sign-in: %d, session %v", rec.Code, sessionCookie(rec) != nil)
			}
			if got := hn.passwordHash("alice"); got != rotated {
				t.Errorf("the reset password was replaced")
			}
			if sessionCookie(hn.post(PathSignIn, signInForm("alice", newPassword))) == nil {
				t.Error("the new password does not sign in")
			}
		})
	}
}

// SPEC 12.12: of two password changes that checked the same current
// password, the second is refused once the first has landed, and keeps no
// session the first ended.
func TestPasswordChangeRacingAnotherIsRefused(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	ctx := context.Background()
	u, _, _ := hn.store.UserByUsername(ctx, "alice")
	first, err := auth.Hash("the first new passphrase")
	if err != nil {
		t.Fatal(err)
	}
	landBetween(t, func() {
		if ok, err := hn.store.ChangePasswordEndSessions(ctx, u.ID, u.PasswordHash, first); err != nil || !ok {
			t.Errorf("the first change: ok=%v err=%v", ok, err)
		}
	})
	rec := hn.post(pathUserPassword, passwordForm(testPassword, newPassword, newPassword), withCookie(c))
	if rec.Code != http.StatusConflict || sessionCookie(rec) != nil {
		t.Fatalf("the second change: %d, session %v", rec.Code, sessionCookie(rec) != nil)
	}
	if hn.passwordHash("alice") != first {
		t.Error("the second change replaced the first")
	}
	if got := hn.audits(AuditPasswordChange); len(got) != 0 {
		t.Errorf("a refused change was audited: %q", got)
	}
}
