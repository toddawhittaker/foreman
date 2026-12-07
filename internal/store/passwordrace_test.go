package store

import (
	"context"
	"testing"
)

// SPEC 12.12: a sign-in that checked a hash a password change has since
// replaced gets no session, and its rehash cannot put the old password back.
func TestCreateSessionIfPasswordAfterAChange(t *testing.T) {
	for _, rehash := range []string{"", "old-rehashed"} {
		s, _ := openTemp(t)
		ctx := context.Background()
		u, _ := s.CreateUser(ctx, "alice", "old", t0)
		// The sign-in read "old" and checked the password; the change lands.
		if err := s.SetPasswordEndSessions(ctx, u.ID, "new"); err != nil {
			t.Fatal(err)
		}
		ok, err := s.CreateSessionIfPassword(ctx, "stale", u.ID, "old", rehash, t0)
		if err != nil || ok {
			t.Errorf("rehash %q: stale sign-in got ok=%v err=%v", rehash, ok, err)
		}
		if _, _, found, _ := s.SessionUser(ctx, "stale"); found {
			t.Errorf("rehash %q: the stale sign-in has a session", rehash)
		}
		if got, _, _ := s.UserByID(ctx, u.ID); got.PasswordHash != "new" {
			t.Errorf("rehash %q: the hash is now %q", rehash, got.PasswordHash)
		}
	}
}

// SPEC 12.12: a sign-in whose hash still stands gets its session, and a
// rehash replaces the hash.
func TestCreateSessionIfPassword(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "alice", "old", t0)
	if ok, err := s.CreateSessionIfPassword(ctx, "s1", u.ID, "old", "", t0); err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if ok, err := s.CreateSessionIfPassword(ctx, "s2", u.ID, "old", "fresh", t0); err != nil || !ok {
		t.Fatalf("with rehash: ok=%v err=%v", ok, err)
	}
	for _, h := range []string{"s1", "s2"} {
		if _, _, found, _ := s.SessionUser(ctx, h); !found {
			t.Errorf("no session %s", h)
		}
	}
	if got, _, _ := s.UserByID(ctx, u.ID); got.PasswordHash != "fresh" {
		t.Errorf("hash %q", got.PasswordHash)
	}
}

// SPEC 12.12: of two password changes that both checked the same current
// password, only the first is made; the second changes nothing.
func TestChangePasswordEndSessionsOnce(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	u, _ := s.CreateUser(ctx, "alice", "old", t0)
	if created, err := s.CreateSessionIfUnblocked(ctx, "a1", u.ID, t0); err != nil || !created {
		t.Fatalf("create session: created %v, err %v", created, err)
	}
	if ok, err := s.ChangePasswordEndSessions(ctx, u.ID, "old", "first"); err != nil || !ok {
		t.Fatalf("first change: ok=%v err=%v", ok, err)
	}
	if _, _, found, _ := s.SessionUser(ctx, "a1"); found {
		t.Error("a session survived the change")
	}
	if created, err := s.CreateSessionIfUnblocked(ctx, "a2", u.ID, t0); err != nil || !created {
		t.Fatalf("create session: created %v, err %v", created, err)
	}
	if ok, err := s.ChangePasswordEndSessions(ctx, u.ID, "old", "second"); err != nil || ok {
		t.Fatalf("second change: ok=%v err=%v", ok, err)
	}
	if got, _, _ := s.UserByID(ctx, u.ID); got.PasswordHash != "first" {
		t.Errorf("hash %q", got.PasswordHash)
	}
	if _, _, found, _ := s.SessionUser(ctx, "a2"); !found {
		t.Error("a refused change ended a session")
	}
}
