package store

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// SPEC 12.12: usernames stay unique whatever their case, and a rename
// keeps everything else about the user.
func TestRenameUserKeepsNamesUnique(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "h", t0)
	if _, err := s.CreateUser(ctx, "bob", "h", t0); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{"bob", "BOB", "Bob"} {
		if _, err := s.RenameUser(ctx, alice.ID, taken); !errors.Is(err, ErrUsernameTaken) {
			t.Errorf("rename to %q: %v", taken, err)
		}
	}
	if found, err := s.RenameUser(ctx, alice.ID, "Alicia"); err != nil || !found {
		t.Fatalf("rename = %v, %v", found, err)
	}
	u, ok, _ := s.UserByUsername(ctx, "alicia")
	if !ok || u.ID != alice.ID || u.PasswordHash != "h" {
		t.Errorf("after the rename: %+v %v", u, ok)
	}
	// A change of case alone is the same user keeping the name.
	if found, err := s.RenameUser(ctx, alice.ID, "ALICIA"); err != nil || !found {
		t.Errorf("case-only rename = %v, %v", found, err)
	}
	if found, err := s.RenameUser(ctx, 999, "zed"); err != nil || found {
		t.Errorf("rename of a missing user = %v, %v", found, err)
	}
}

// SPEC 12.12: two renames to the same name at once leave one user with it.
func TestRenameUserRaceKeepsNamesUnique(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, "a", "h", t0)
	b, _ := s.CreateUser(ctx, "b", "h", t0)
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = s.RenameUser(ctx, a.ID, "same") })
	wg.Go(func() { _, _ = s.RenameUser(ctx, b.ID, "SAME") })
	wg.Wait()
	users, _ := s.ListUsers(ctx)
	n := 0
	for _, u := range users {
		if u.Username == "same" || u.Username == "SAME" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d users named same", n)
	}
}

// SPEC 12.12: a reset replaces the hash and ends that user's sessions
// only. A user with no password never gets one, and nobody resets their
// own, nor does a blocked or missing admin.
func TestResetPasswordEndSessions(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "a-hash", t0)
	bob, _ := s.CreateUser(ctx, "bob", "old", t0)
	proxy, _ := s.CreateUser(ctx, "proxy", "", t0)
	oidc, _ := s.CreateOIDCUser(ctx, "carol", "https://id.example.com/", "sub", t0)
	for _, h := range []string{"b1", "b2"} {
		if err := s.CreateSession(ctx, h, bob.ID, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSession(ctx, "a1", alice.ID, t0); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{"proxy": proxy.ID, "oidc": oidc.ID, "self": alice.ID, "missing": 999} {
		if found, err := s.ResetPasswordEndSessions(ctx, id, alice.ID, "new"); err != nil || found {
			t.Errorf("%s reset = %v, %v", name, found, err)
		}
	}
	for _, u := range []User{proxy, oidc} {
		if got, _, _ := s.UserByID(ctx, u.ID); got.PasswordHash != "" {
			t.Errorf("%s got a password", u.Username)
		}
	}
	if found, err := s.ResetPasswordEndSessions(ctx, bob.ID, 999, "new"); err != nil || found {
		t.Errorf("reset by a missing admin = %v, %v", found, err)
	}
	if found, err := s.ResetPasswordEndSessions(ctx, bob.ID, alice.ID, "new"); err != nil || !found {
		t.Fatalf("reset = %v, %v", found, err)
	}
	if u, _, _ := s.UserByID(ctx, bob.ID); u.PasswordHash != "new" {
		t.Errorf("hash %q", u.PasswordHash)
	}
	for _, h := range []string{"b1", "b2"} {
		if _, _, ok, _ := s.SessionUser(ctx, h); ok {
			t.Errorf("session %s survived the reset", h)
		}
	}
	if _, _, ok, _ := s.SessionUser(ctx, "a1"); !ok {
		t.Error("the resetting admin's session went too")
	}
}

// SPEC 12.12: a block ends the user's sessions and refuses new ones; an
// admin cannot block themselves, a blocked admin cannot block anyone, and
// an unblock lets new sessions start while the ended ones stay ended.
func TestBlockUser(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "a", t0)
	bob, _ := s.CreateUser(ctx, "bob", "b", t0)
	for _, h := range []string{"b1", "b2"} {
		if err := s.CreateSession(ctx, h, bob.ID, t0); err != nil {
			t.Fatal(err)
		}
	}
	if done, err := s.BlockUser(ctx, alice.ID, alice.ID); err != nil || done {
		t.Errorf("self-block = %v, %v", done, err)
	}
	if done, err := s.BlockUser(ctx, bob.ID, 999); err != nil || done {
		t.Errorf("block by a missing admin = %v, %v", done, err)
	}
	if done, err := s.BlockUser(ctx, bob.ID, alice.ID); err != nil || !done {
		t.Fatalf("block = %v, %v", done, err)
	}
	if u, _, _ := s.UserByID(ctx, bob.ID); !u.Blocked {
		t.Error("bob is not blocked")
	}
	if done, err := s.BlockUser(ctx, bob.ID, alice.ID); err != nil || done {
		t.Errorf("second block = %v, %v", done, err)
	}
	for _, h := range []string{"b1", "b2"} {
		if _, _, ok, _ := s.SessionUser(ctx, h); ok {
			t.Errorf("session %s survived the block", h)
		}
	}
	// The last unblocked admin: bob, blocked, cannot block alice.
	if done, err := s.BlockUser(ctx, alice.ID, bob.ID); err != nil || done {
		t.Errorf("a blocked admin blocked the last unblocked one = %v, %v", done, err)
	}
	if created, err := s.CreateSessionIfUnblocked(ctx, "b3", bob.ID, t0); err != nil || created {
		t.Errorf("session for a blocked user = %v, %v", created, err)
	}
	if created, err := s.CreateSessionIfPassword(ctx, "b4", bob.ID, "b", "", t0); err != nil || created {
		t.Errorf("password session for a blocked user = %v, %v", created, err)
	}
	if found, err := s.DeleteUser(ctx, alice.ID, bob.ID); err != nil || found {
		t.Errorf("a blocked admin deleted the last unblocked one = %v, %v", found, err)
	}

	if done, err := s.UnblockUser(ctx, bob.ID); err != nil || !done {
		t.Fatalf("unblock = %v, %v", done, err)
	}
	if done, err := s.UnblockUser(ctx, bob.ID); err != nil || done {
		t.Errorf("second unblock = %v, %v", done, err)
	}
	if _, _, ok, _ := s.SessionUser(ctx, "b1"); ok {
		t.Error("an ended session came back with the unblock")
	}
	if created, err := s.CreateSessionIfUnblocked(ctx, "b5", bob.ID, t0); err != nil || !created {
		t.Errorf("session after the unblock = %v, %v", created, err)
	}
}

// SPEC 12.12: two admins blocking each other at once always leave one of
// them unblocked.
func TestBlockUserMutualRaceKeepsOne(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for range 20 {
		a, _ := s.CreateUser(ctx, "a", "h", t0)
		b, _ := s.CreateUser(ctx, "b", "h", t0)
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = s.BlockUser(ctx, b.ID, a.ID) })
		wg.Go(func() { _, _ = s.BlockUser(ctx, a.ID, b.ID) })
		wg.Wait()
		ua, _, _ := s.UserByID(ctx, a.ID)
		ub, _, _ := s.UserByID(ctx, b.ID)
		if ua.Blocked && ub.Blocked {
			t.Fatal("both admins blocked each other")
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM users"); err != nil {
			t.Fatal(err)
		}
	}
}

// SPEC 12.12: a token read back carries whether its owner is blocked now.
func TestAPITokenCarriesOwnerBlocked(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "a", t0)
	bob, _ := s.CreateUser(ctx, "bob", "b", t0)
	tok, err := s.CreateAPIToken(ctx, bob.ID, "t", "read", "hash", t0)
	if err != nil {
		t.Fatal(err)
	}
	if tok.OwnerBlocked {
		t.Fatal("blocked before the block")
	}
	if _, err := s.BlockUser(ctx, bob.ID, alice.ID); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.APITokenByHash(ctx, "hash"); !got.OwnerBlocked {
		t.Error("by hash: not blocked")
	}
	if got, _ := s.APIToken(ctx, tok.ID); !got.OwnerBlocked {
		t.Error("by id: not blocked")
	}
}
