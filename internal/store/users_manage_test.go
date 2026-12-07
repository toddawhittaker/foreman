package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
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
	by := alice.ID
	for _, taken := range []string{"bob", "BOB", "Bob"} {
		if _, err := s.RenameUser(ctx, alice.ID, by, taken); !errors.Is(err, ErrUsernameTaken) {
			t.Errorf("rename to %q: %v", taken, err)
		}
	}
	if found, err := s.RenameUser(ctx, alice.ID, by, "Alicia"); err != nil || !found {
		t.Fatalf("rename = %v, %v", found, err)
	}
	u, ok, _ := s.UserByUsername(ctx, "alicia")
	if !ok || u.ID != alice.ID || u.PasswordHash != "h" {
		t.Errorf("after the rename: %+v %v", u, ok)
	}
	// A change of case alone is the same user keeping the name.
	if found, err := s.RenameUser(ctx, alice.ID, by, "ALICIA"); err != nil || !found {
		t.Errorf("case-only rename = %v, %v", found, err)
	}
	if found, err := s.RenameUser(ctx, 999, by, "zed"); err != nil || found {
		t.Errorf("rename of a missing user = %v, %v", found, err)
	}
}

// SPEC 12.12: names are unique under Unicode case folding, not only ASCII
// case, for a new user and for a rename, whatever the NFC or NFD spelling.
func TestUsernamesUniqueUnderUnicodeFolding(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	emile, err := s.CreateUser(ctx, "Émile", "h", t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"émile", "ÉMILE", "e\u0301mile"} {
		if _, err := s.CreateUser(ctx, name, "h", t0); !errors.Is(err, ErrUsernameTaken) {
			t.Errorf("CreateUser(%q) = %v, want ErrUsernameTaken", name, err)
		}
		if _, err := s.CreateOIDCUser(ctx, name, "https://id.example.com/", "sub-"+name, t0); !errors.Is(err, ErrUsernameTaken) {
			t.Errorf("CreateOIDCUser(%q) = %v, want ErrUsernameTaken", name, err)
		}
	}
	bob, _ := s.CreateUser(ctx, "bob", "h", t0)
	if _, err := s.RenameUser(ctx, bob.ID, emile.ID, "émile"); !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("rename to émile = %v, want ErrUsernameTaken", err)
	}
	// Émile may change the case of their own name.
	if found, err := s.RenameUser(ctx, emile.ID, bob.ID, "émile"); err != nil || !found {
		t.Errorf("own case change = %v, %v", found, err)
	}
}

// SPEC 12.12: a blocked or missing admin can neither rename nor unblock.
func TestRenameAndUnblockNeedActiveAdmin(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "a", t0)
	bob, _ := s.CreateUser(ctx, "bob", "b", t0)
	carol, _ := s.CreateUser(ctx, "carol", "c", t0)
	for _, id := range []int64{bob.ID, carol.ID} {
		if done, err := s.BlockUser(ctx, id, alice.ID); err != nil || !done {
			t.Fatalf("block = %v, %v", done, err)
		}
	}
	for name, by := range map[string]int64{"blocked": bob.ID, "missing": 999} {
		if found, err := s.RenameUser(ctx, alice.ID, by, "mallory"); err != nil || found {
			t.Errorf("rename by a %s admin = %v, %v", name, found, err)
		}
		if done, err := s.UnblockUser(ctx, carol.ID, by); err != nil || done {
			t.Errorf("unblock by a %s admin = %v, %v", name, done, err)
		}
	}
	// A blocked admin cannot unblock themselves either.
	if done, err := s.UnblockUser(ctx, bob.ID, bob.ID); err != nil || done {
		t.Errorf("self-unblock by a blocked admin = %v, %v", done, err)
	}
	if u, _, _ := s.UserByID(ctx, alice.ID); u.Username != "alice" {
		t.Errorf("alice renamed to %q", u.Username)
	}
	if u, _, _ := s.UserByID(ctx, carol.ID); !u.Blocked {
		t.Error("carol unblocked")
	}
}

// SPEC 12.12: two renames to the same name at once leave one user with it.
func TestRenameUserRaceKeepsNamesUnique(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	a, _ := s.CreateUser(ctx, "a", "h", t0)
	b, _ := s.CreateUser(ctx, "b", "h", t0)
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = s.RenameUser(ctx, a.ID, a.ID, "same") })
	wg.Go(func() { _, _ = s.RenameUser(ctx, b.ID, b.ID, "SAME") })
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
		if created, err := s.CreateSessionIfUnblocked(ctx, h, bob.ID, t0); err != nil || !created {
			t.Fatalf("create session: created %v, err %v", created, err)
		}
	}
	if created, err := s.CreateSessionIfUnblocked(ctx, "a1", alice.ID, t0); err != nil || !created {
		t.Fatalf("create session: created %v, err %v", created, err)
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
		if created, err := s.CreateSessionIfUnblocked(ctx, h, bob.ID, t0); err != nil || !created {
			t.Fatalf("create session: created %v, err %v", created, err)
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

	if done, err := s.UnblockUser(ctx, bob.ID, alice.ID); err != nil || !done {
		t.Fatalf("unblock = %v, %v", done, err)
	}
	if done, err := s.UnblockUser(ctx, bob.ID, alice.ID); err != nil || done {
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

// SPEC 12.12: a schema-15 database upgrades to 16 with every user
// unblocked and every API token still accepted.
func TestBlockedMigrationKeepsUsersAndTokens(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "f.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) < 16 || ms[15].version != 16 {
		t.Fatalf("migration 16 is not the sixteenth: %d migrations", len(ms))
	}
	if err := applyMigrations(ctx, db, ms[:15]); err != nil {
		t.Fatal(err)
	}
	if v := pragma(t, db, "user_version"); v != "15" {
		t.Fatalf("user_version = %s before the upgrade, want 15", v)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'alice', 'h', 'admin', 5), (2, 'bob', '', 'admin', 5)`,
		`INSERT INTO api_tokens (user_id, name, scope, secret_hash, created_at, period_start) VALUES (1, 'a', 'admin', 'ha', 5, 5), (2, 'b', 'read', 'hb', 5, 5)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigrations(ctx, db, ms[:16]); err != nil {
		t.Fatal(err)
	}
	if v := pragma(t, db, "user_version"); v != "16" {
		t.Errorf("user_version = %s after the upgrade, want 16", v)
	}
	s := &Store{db: db}
	for _, id := range []int64{1, 2} {
		if u, ok, err := s.UserByID(ctx, id); err != nil || !ok || u.Blocked {
			t.Errorf("user %d after the upgrade: %+v %v %v", id, u, ok, err)
		}
	}
	for _, h := range []string{"ha", "hb"} {
		tok, ok, err := s.APITokenByHash(ctx, h)
		if err != nil || !ok || tok.OwnerBlocked || !tok.RevokedAt.IsZero() {
			t.Errorf("token %s after the upgrade: %+v %v %v", h, tok, ok, err)
		}
	}
}

// SPEC 12.12: a lookup by name uses the rule uniqueness uses, so every
// name that would be refused as taken finds the user who has it.
func TestUserByUsernameFoldsLikeUniqueness(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	emile, err := s.CreateUser(ctx, "Émile", "h", t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Émile", "émile", "ÉMILE", "émile", "Émile"} {
		u, found, err := s.UserByUsername(ctx, name)
		if err != nil || !found || u.ID != emile.ID {
			t.Errorf("UserByUsername(%q) = %+v, %v, %v; want Émile", name, u, found, err)
		}
	}
	if _, found, err := s.UserByUsername(ctx, "emile"); err != nil || found {
		t.Errorf("UserByUsername(emile) found %v, err %v; want none", found, err)
	}
}

// A non-ASCII letter that folds to an ASCII one (the long s) does not make
// a name match an ASCII name, so "ſam" can never sign in as "sam" (SPEC
// 12.12).
func TestLongSDoesNotMatchAnASCIIName(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, "sam", "h", t0); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.UserByUsername(ctx, "ſam"); err != nil || found {
		t.Errorf("UserByUsername(ſam) found %v, err %v; want none", found, err)
	}
	if NameKey("ſam") == NameKey("sam") || NameKey("SAM") != NameKey("sam") {
		t.Error("NameKey must keep ſam apart from sam and join SAM with sam")
	}
}

// A database from before names were folded can hold two users whose names
// fold together. A name that matches neither exactly (here the NFD form)
// finds no one: it fails with ErrAmbiguousName instead of signing in as
// either.
func TestTwoFoldedMatchesAreRefused(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for _, name := range []string{"Émile", "émile"} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, created_at) VALUES (?, 'h', 'admin', 5)`, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.UserByUsername(ctx, "E\u0301mile"); !errors.Is(err, ErrAmbiguousName) {
		t.Errorf("UserByUsername(NFD Émile) err = %v, want ErrAmbiguousName", err)
	}
	// An exact match still finds its own user.
	if u, found, err := s.UserByUsername(ctx, "émile"); err != nil || !found || u.Username != "émile" {
		t.Errorf("UserByUsername(émile) = %+v, %v, %v", u, found, err)
	}
}
