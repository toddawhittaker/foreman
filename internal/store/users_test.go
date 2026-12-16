package store

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"
)

func TestListUsersOldestFirst(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.CreateUser(ctx, "bob", "", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateOIDCUser(ctx, "carol", testIssuer, "sub-c", t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateFirstAdmin(ctx, "alice", "hash", t0); err == nil {
		t.Fatal("CreateFirstAdmin with users present succeeded")
	}
	if _, err := s.CreateUser(ctx, "alice", "hash", t0); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range got {
		names = append(names, u.Username)
	}
	if len(names) != 3 || names[0] != "alice" || names[1] != "bob" || names[2] != "carol" {
		t.Fatalf("ListUsers = %v", names)
	}
	if got[0].PasswordHash != "hash" || got[2].OIDCSubject != "sub-c" || !got[1].CreatedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("fields not read: %+v", got)
	}
}

// SPEC 12.12: a deleted user's sessions and API tokens go with them by
// cascade; their audit entries keep the name (SPEC 12.9).
func TestDeleteUserCascades(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, err := s.CreateUser(ctx, "alice", "h", t0)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.CreateUser(ctx, "bob", "h", t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []User{alice, bob} {
		if created, err := s.CreateSessionIfUnblocked(ctx, "session-"+u.Username, u.ID, t0); err != nil || !created {
			t.Fatalf("create session: created %v, err %v", created, err)
		}
		if _, err := s.CreateAPIToken(ctx, u.ID, "T", "read", "secret-"+u.Username, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddAudit(ctx, AuditEntry{Time: t0, UserID: bob.ID, Username: "bob", Action: "start"}); err != nil {
		t.Fatal(err)
	}

	found, err := s.DeleteUser(ctx, bob.ID, alice.ID)
	if err != nil || !found {
		t.Fatalf("DeleteUser = %v, %v", found, err)
	}
	if _, _, ok, _ := s.SessionUser(ctx, "session-bob"); ok {
		t.Error("bob's session survived")
	}
	if _, ok, _ := s.APITokenByHash(ctx, "secret-bob"); ok {
		t.Error("bob's token survived")
	}
	if _, _, ok, _ := s.SessionUser(ctx, "session-alice"); !ok {
		t.Error("alice's session went too")
	}
	if _, ok, _ := s.APITokenByHash(ctx, "secret-alice"); !ok {
		t.Error("alice's token went too")
	}
	entries, err := s.ListAudit(ctx, AuditFilter{Limit: 10})
	if err != nil || len(entries) != 1 || entries[0].Username != "bob" || entries[0].UserID != 0 {
		t.Errorf("audit after delete = %+v, %v", entries, err)
	}
	if found, err := s.DeleteUser(ctx, bob.ID, alice.ID); err != nil || found {
		t.Errorf("second delete = %v, %v", found, err)
	}
}

// SPEC 12.12: deleting yourself is refused, and so is a delete by a user
// who no longer exists.
func TestDeleteUserNeedsALiveOtherDeleter(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "h", t0)
	bob, _ := s.CreateUser(ctx, "bob", "h", t0)
	if found, err := s.DeleteUser(ctx, alice.ID, alice.ID); err != nil || found {
		t.Errorf("self delete = %v, %v", found, err)
	}
	if found, err := s.DeleteUser(ctx, alice.ID, 999); err != nil || found {
		t.Errorf("delete by a missing user = %v, %v", found, err)
	}
	if found, err := s.DeleteUser(ctx, alice.ID, bob.ID); err != nil || !found {
		t.Errorf("delete = %v, %v", found, err)
	}
}

// SPEC 12.12: two users deleting each other at once never empty the table.
func TestDeleteUserMutualRaceKeepsOne(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for range 20 {
		alice, err := s.CreateUser(ctx, "alice", "h", t0)
		if err != nil {
			t.Fatal(err)
		}
		bob, err := s.CreateUser(ctx, "bob", "h", t0)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = s.DeleteUser(ctx, bob.ID, alice.ID) })
		wg.Go(func() { _, _ = s.DeleteUser(ctx, alice.ID, bob.ID) })
		wg.Wait()
		users, err := s.ListUsers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(users) != 1 {
			t.Fatalf("%d users left, want 1", len(users))
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM users"); err != nil {
			t.Fatal(err)
		}
	}
}

// SPEC 12.12: a password change ends every session of that user only.
func TestSetPasswordEndSessions(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	alice, _ := s.CreateUser(ctx, "alice", "old", t0)
	bob, _ := s.CreateUser(ctx, "bob", "h", t0)
	for _, h := range []string{"a1", "a2"} {
		if created, err := s.CreateSessionIfUnblocked(ctx, h, alice.ID, t0); err != nil || !created {
			t.Fatalf("create session: created %v, err %v", created, err)
		}
	}
	if created, err := s.CreateSessionIfUnblocked(ctx, "b1", bob.ID, t0); err != nil || !created {
		t.Fatalf("create session: created %v, err %v", created, err)
	}
	if err := s.SetPasswordEndSessions(ctx, alice.ID, "new"); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := s.UserByID(ctx, alice.ID); u.PasswordHash != "new" {
		t.Errorf("hash %q", u.PasswordHash)
	}
	for _, h := range []string{"a1", "a2"} {
		if _, _, ok, _ := s.SessionUser(ctx, h); ok {
			t.Errorf("session %s survived", h)
		}
	}
	if _, _, ok, _ := s.SessionUser(ctx, "b1"); !ok {
		t.Error("bob's session went too")
	}
	if err := s.SetPasswordEndSessions(ctx, 999, "x"); err == nil {
		t.Error("a missing user was accepted")
	}
}

// SPEC 12.7, 12.9: creating a user while another connection holds the
// write lock waits for it and succeeds. A transaction that read first and
// only then asked for the lock would fail at once with a busy error, which
// turned one of several racing first sign-ins into a server error.
func TestCreateUserWaitsForAnotherWriter(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	other, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	conn, err := other.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, role, created_at) VALUES ('bob', '', 'admin', 0)"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.CreateOIDCUser(ctx, "carol", testIssuer, "sub-c", t0)
		done <- err
	}()
	// Long enough for the create to read and reach its write while the
	// lock is held; far below the busy timeout.
	time.Sleep(200 * time.Millisecond)
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("create while another writer held the lock: %v", err)
	}
}
