package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CreateSession records a session. tokenHash is the SHA-256 of the cookie
// token, in lowercase hex; the token itself is never stored.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at) VALUES (?, ?, ?, ?)",
		tokenHash, userID, now.Unix(), now.Unix())
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// CreateSessionIfUnblocked is CreateSession for a user who may have been
// blocked since they were looked up: the check is part of the insert, so a
// sign-in that raced a block gets no session (SPEC 12.12). created is
// false when the user is blocked or gone.
func (s *Store) CreateSessionIfUnblocked(ctx context.Context, tokenHash string, userID int64, now time.Time) (created bool, err error) {
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at) "+
			"SELECT ?, id, ?, ? FROM users WHERE id = ? AND blocked = 0",
		tokenHash, now.Unix(), now.Unix(), userID)
	if err != nil {
		return false, fmt.Errorf("create session: %w", err)
	}
	return affected(res, "create session")
}

// CreateSessionIfPassword records a session for a password sign-in only
// while the user's hash is still verified, the one the sign-in checked, so
// a sign-in that raced a password change gets no session (SPEC 12.12).
// With rehash set it first replaces verified with rehash under the same
// condition, in the same transaction, so a stale rehash cannot put an old
// password back. created is false when the hash had changed or the user is
// blocked (SPEC 12.12).
func (s *Store) CreateSessionIfPassword(ctx context.Context, tokenHash string, userID int64, verified, rehash string, now time.Time) (created bool, err error) {
	err = s.inTx(ctx, "create session", func(tx *sql.Tx) error {
		current := verified
		if rehash != "" {
			swapped, err := swapPasswordHash(ctx, tx, userID, verified, rehash)
			if err != nil || !swapped {
				return err
			}
			current = rehash
		}
		res, err := tx.ExecContext(ctx,
			"INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at) "+
				"SELECT ?, id, ?, ? FROM users WHERE id = ? AND password_hash = ? AND blocked = 0",
			tokenHash, now.Unix(), now.Unix(), userID, current)
		if err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		created = n > 0
		return nil
	})
	return created, err
}

// SessionUser returns the session's user and last-seen time. found is false
// when no such session exists.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (userID int64, lastSeen time.Time, found bool, err error) {
	var seen int64
	err = s.db.QueryRowContext(ctx,
		"SELECT user_id, last_seen_at FROM sessions WHERE token_hash = ?", tokenHash).Scan(&userID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, fmt.Errorf("look up session: %w", err)
	}
	return userID, time.Unix(seen, 0).UTC(), true, nil
}

// TouchSession sets the session's last-seen time.
func (s *Store) TouchSession(ctx context.Context, tokenHash string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE sessions SET last_seen_at = ? WHERE token_hash = ?", now.Unix(), tokenHash)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession ends a session. A missing session is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteSessionsIdleSince removes sessions last seen before cutoff and
// returns how many it removed.
func (s *Store) DeleteSessionsIdleSince(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE last_seen_at < ?", cutoff.Unix())
	if err != nil {
		return 0, fmt.Errorf("delete idle sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete idle sessions: %w", err)
	}
	return n, nil
}
