package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// User is one account. Every user is an admin in v1 (SPEC 12.1).
type User struct {
	ID           int64
	Username     string
	PasswordHash string // "" for header-created and OIDC users
	Role         string
	CreatedAt    time.Time
	// OIDCIssuer and OIDCSubject name the user at their identity provider;
	// both are "" for a user with no OIDC link (SPEC 12.7).
	OIDCIssuer, OIDCSubject string
	// Blocked users cannot sign in by any method, and their API tokens are
	// refused (SPEC 12.12).
	Blocked bool
}

// ErrAdminExists is returned by CreateFirstAdmin when any user already exists.
var ErrAdminExists = errors.New("store: an admin already exists")

// ErrUsernameTaken is returned when a username is already in use, ignoring case.
var ErrUsernameTaken = errors.New("store: username taken")

// ErrAmbiguousName is returned when two users' names are the same under
// NameKey, which only a database from before names were folded can hold.
// Nobody signs in under such a name until an admin renames one of them.
var ErrAmbiguousName = errors.New("store: two users share this name")

// ErrNotLinkable is returned by LinkOIDC when the user has a password or
// is already linked (SPEC 12.7).
var ErrNotLinkable = errors.New("store: user cannot be linked to an OIDC subject")

const userColumns = "id, username, password_hash, role, created_at, oidc_issuer, oidc_subject, blocked"

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	var created int64
	var issuer, subject sql.NullString
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &created, &issuer, &subject, &u.Blocked); err != nil {
		return User{}, err
	}
	u.CreatedAt = time.Unix(created, 0).UTC()
	u.OIDCIssuer, u.OIDCSubject = issuer.String, subject.String
	return u, nil
}

// HasUsers reports whether at least one user exists.
func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&has)
	if err != nil {
		return false, fmt.Errorf("check for users: %w", err)
	}
	return has, nil
}

// CreateFirstAdmin inserts the user only if the table is empty. The check and
// the insert are one statement, so two racing calls cannot both succeed.
func (s *Store) CreateFirstAdmin(ctx context.Context, username, passwordHash string, now time.Time) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`INSERT INTO users (username, password_hash, role, created_at)
		 SELECT ?, ?, 'admin', ? WHERE NOT EXISTS (SELECT 1 FROM users)
		 RETURNING `+userColumns,
		username, passwordHash, now.Unix())
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrAdminExists
	}
	if err != nil {
		return User{}, fmt.Errorf("create first admin: %w", err)
	}
	return u, nil
}

// CreateUser adds an admin user. It returns ErrUsernameTaken when the name
// is in use, whatever its case, under Unicode case folding.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, now time.Time) (User, error) {
	return s.insertUser(ctx, "create user", username,
		`INSERT INTO users (username, password_hash, role, created_at)
		 VALUES (?, ?, 'admin', ?) RETURNING `+userColumns,
		username, passwordHash, now.Unix())
}

// CreateOIDCUser adds an admin user with no password, linked to an identity
// provider's subject in the same insert, so no other sign-in can see the
// user unlinked (SPEC 12.7). It returns ErrUsernameTaken when the name, or
// the subject, is already in use.
func (s *Store) CreateOIDCUser(ctx context.Context, username, issuer, subject string, now time.Time) (User, error) {
	return s.insertUser(ctx, "create oidc user", username,
		`INSERT INTO users (username, password_hash, role, created_at, oidc_issuer, oidc_subject)
		 VALUES (?, '', 'admin', ?, ?, ?) RETURNING `+userColumns,
		username, now.Unix(), issuer, subject)
}

// insertUser runs an insert of a user named username, returning the new
// row, after checking in the same transaction that no user has the name
// under Unicode case folding (SPEC 12.12).
func (s *Store) insertUser(ctx context.Context, what, username, query string, args ...any) (u User, err error) {
	err = s.inTx(ctx, what, func(tx *sql.Tx) error {
		if err := nameFree(ctx, tx, username, 0); err != nil {
			return err
		}
		u, err = scanUser(tx.QueryRowContext(ctx, query, args...))
		if isUniqueViolation(err) {
			return ErrUsernameTaken
		}
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	})
	return u, err
}

// nameFree returns ErrUsernameTaken when a user other than except has a
// name that is the same as name under sameName. The unique index folds
// only ASCII (COLLATE NOCASE), so without this "Émile" and "émile" could
// be two users (SPEC 12.12).
func nameFree(ctx context.Context, tx *sql.Tx, name string, except int64) error {
	_, found, err := userIDByName(ctx, tx, "check username", name, except)
	if err != nil {
		return err
	}
	if found {
		return ErrUsernameTaken
	}
	return nil
}

// sameName reports whether two usernames name one user: their NameKeys
// are equal (SPEC 12.12). Uniqueness and lookup by name both use it, so a
// name refused as taken always finds the user who has it.
func sameName(a, b string) bool {
	return NameKey(a) == NameKey(b)
}

// NameKey is the form two usernames share exactly when they name one user:
// NFC, then each letter mapped to one member of its simple case-folding
// orbit. A letter folds only to letters on its own side of ASCII, so a
// non-ASCII letter that folds to an ASCII one (the long s, ſ) never makes
// a name match an ASCII name: "ſam" is not "sam" (SPEC 12.12). The sign-in
// limiter keys its per-name counts by it too.
func NameKey(name string) string {
	return strings.Map(foldRune, norm.NFC.String(name))
}

// foldRune is the smallest rune in r's simple case-folding orbit that is
// on the same side of ASCII as r.
func foldRune(r rune) rune {
	ascii := r < utf8.RuneSelf
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if (f < utf8.RuneSelf) == ascii {
			least = min(least, f)
		}
	}
	return least
}

// userIDByName finds the id of a user other than except whose name is the
// same as name under sameName. The users table is small, so reading every
// name is cheap.
func userIDByName(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, what, name string, except int64) (match int64, found bool, err error) {
	rows, err := q.QueryContext(ctx, "SELECT id, username FROM users WHERE id <> ?", except)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", what, err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("%s: %w", what, cerr)
		}
	}()
	for rows.Next() {
		var (
			id   int64
			have string
		)
		if err := rows.Scan(&id, &have); err != nil {
			return 0, false, fmt.Errorf("%s: %w", what, err)
		}
		if !sameName(have, name) {
			continue
		}
		if found {
			// A database from before names were folded can hold two such
			// users; picking one could sign a person in as the other.
			return 0, false, fmt.Errorf("%s: %w", what, ErrAmbiguousName)
		}
		match, found = id, true
	}
	if err := rows.Err(); err != nil {
		return 0, false, fmt.Errorf("%s: %w", what, err)
	}
	return match, found, nil
}

// UserByUsername finds a user by name under sameName, the rule uniqueness
// uses (SPEC 12.12). An exact match, ignoring ASCII case, wins first, as it
// always has.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, bool, error) {
	u, found, err := s.queryUser(ctx, "SELECT "+userColumns+" FROM users WHERE username = ?", username)
	if err != nil || found {
		return u, found, err
	}
	id, found, err := userIDByName(ctx, s.db, "look up user", username, 0)
	if err != nil || !found {
		return User{}, false, err
	}
	return s.UserByID(ctx, id)
}

// UserByID finds a user by id.
func (s *Store) UserByID(ctx context.Context, id int64) (User, bool, error) {
	return s.queryUser(ctx, "SELECT "+userColumns+" FROM users WHERE id = ?", id)
}

// UserByOIDC finds the user linked to an identity provider's subject. Both
// are compared exactly.
func (s *Store) UserByOIDC(ctx context.Context, issuer, subject string) (User, bool, error) {
	return s.queryUser(ctx, "SELECT "+userColumns+" FROM users WHERE oidc_issuer = ? AND oidc_subject = ?", issuer, subject)
}

// LinkOIDC links a user to an identity provider's subject. Only a user with
// no password and no link may be linked, and the check is part of the
// update, so a racing link cannot slip past it (SPEC 12.7). It returns
// ErrNotLinkable otherwise, and when the subject is already linked to
// another user.
func (s *Store) LinkOIDC(ctx context.Context, id int64, issuer, subject string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE users SET oidc_issuer = ?, oidc_subject = ?
		 WHERE id = ? AND password_hash = '' AND oidc_issuer IS NULL`,
		issuer, subject, id)
	if isUniqueViolation(err) {
		return ErrNotLinkable
	}
	if err != nil {
		return fmt.Errorf("link oidc subject: %w", err)
	}
	if linked, err := affected(res, "link oidc subject"); err != nil {
		return err
	} else if !linked {
		return ErrNotLinkable
	}
	return nil
}

// ListUsers returns every user, oldest first.
func (s *Store) ListUsers(ctx context.Context) (_ []User, err error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userColumns+" FROM users ORDER BY created_at, id")
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("list users: %w", cerr)
		}
	}()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return out, nil
}

// DeleteUser removes user id on behalf of user by. Their sessions and API
// tokens go with them by the tables' foreign key cascades, and their audit
// entries keep the name (SPEC 12.9). One statement also requires by to
// still exist, be unblocked and differ from id, so two users deleting
// each other at once can never leave the table without an unblocked user
// (SPEC 12.12). found is false when nothing was deleted.
func (s *Store) DeleteUser(ctx context.Context, id, by int64) (found bool, err error) {
	res, err := s.db.ExecContext(ctx,
		"DELETE FROM users WHERE id = ? AND id <> ? AND "+byActiveAdmin, id, by, by)
	if err != nil {
		return false, fmt.Errorf("delete user: %w", err)
	}
	return affected(res, "delete user")
}

// byActiveAdmin is the condition, with by's id as its one argument, that
// the user acting still exists, is an admin and is not blocked. An action
// that ends another user's access requires it, so the acting admin is
// always left as an unblocked admin (SPEC 12.12).
const byActiveAdmin = "EXISTS (SELECT 1 FROM users WHERE id = ? AND role = 'admin' AND blocked = 0)"

// RenameUser gives user id a new name on behalf of user by, who must be an
// unblocked admin (SPEC 12.12). It returns ErrUsernameTaken when another
// user has the name, whatever its case, under Unicode case folding. found
// is false when nothing was renamed: no such user, or by may not act.
func (s *Store) RenameUser(ctx context.Context, id, by int64, name string) (found bool, err error) {
	err = s.inTx(ctx, "rename user", func(tx *sql.Tx) error {
		if err := nameFree(ctx, tx, name, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "UPDATE users SET username = ? WHERE id = ? AND "+byActiveAdmin, name, id, by)
		if isUniqueViolation(err) {
			return ErrUsernameTaken
		}
		if err != nil {
			return fmt.Errorf("rename user: %w", err)
		}
		found, err = affected(res, "rename user")
		return err
	})
	return found, err
}

// ResetPasswordEndSessions replaces the password hash of user id, on
// behalf of another user by, and ends every session of user id, in one
// transaction. Only a user who already has a password gets one, so a reset
// can never let a proxy or single sign-on user past the proxy or the
// identity provider (SPEC 12.12). found is false when nothing was done.
func (s *Store) ResetPasswordEndSessions(ctx context.Context, id, by int64, hash string) (found bool, err error) {
	err = s.inTx(ctx, "reset password", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE users SET password_hash = ? WHERE id = ? AND id <> ? AND password_hash <> '' AND "+byActiveAdmin,
			hash, id, by, by)
		if err != nil {
			return fmt.Errorf("reset password: %w", err)
		}
		if found, err = affected(res, "reset password"); err != nil || !found {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return fmt.Errorf("reset password: end sessions: %w", err)
		}
		return nil
	})
	return found, err
}

// BlockUser blocks user id on behalf of user by and ends every session of
// user id, in one transaction. Blocking yourself is refused, and by must be
// an unblocked admin, so the acting admin always remains unblocked and
// Foreman always keeps one (SPEC 12.12). done is false when nothing was
// done: no such user, already blocked, or one of those refusals.
func (s *Store) BlockUser(ctx context.Context, id, by int64) (done bool, err error) {
	err = s.inTx(ctx, "block user", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE users SET blocked = 1 WHERE id = ? AND id <> ? AND blocked = 0 AND "+byActiveAdmin,
			id, by, by)
		if err != nil {
			return fmt.Errorf("block user: %w", err)
		}
		if done, err = affected(res, "block user"); err != nil || !done {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return fmt.Errorf("block user: end sessions: %w", err)
		}
		return nil
	})
	return done, err
}

// UnblockUser lets user id sign in again, on behalf of user by, who must
// be an unblocked admin (SPEC 12.12). Sessions ended by the block stay
// ended. done is false when the user was not blocked, does not exist, or
// by may not act.
func (s *Store) UnblockUser(ctx context.Context, id, by int64) (done bool, err error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE users SET blocked = 0 WHERE id = ? AND blocked = 1 AND "+byActiveAdmin, id, by)
	if err != nil {
		return false, fmt.Errorf("unblock user: %w", err)
	}
	return affected(res, "unblock user")
}

// affected reports whether res changed any row.
func affected(res sql.Result, what string) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return n > 0, nil
}

func (s *Store) queryUser(ctx context.Context, query string, args ...any) (User, bool, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("look up user: %w", err)
	}
	return u, true, nil
}

// SetPasswordEndSessions replaces a user's password hash and ends all of
// their sessions in one transaction, so a failure never leaves old
// sessions alive under a new password (SPEC 12.12).
func (s *Store) SetPasswordEndSessions(ctx context.Context, id int64, hash string) error {
	return s.inTx(ctx, "set password", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ?", hash, id)
		if err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if found, err := affected(res, "set password"); err != nil {
			return err
		} else if !found {
			return fmt.Errorf("set password: no user with id %d", id)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return fmt.Errorf("set password: end sessions: %w", err)
		}
		return nil
	})
}

// ChangePasswordEndSessions is SetPasswordEndSessions for a change that
// checked the current password: it replaces the hash only while it is still
// old, the one checked, so of two changes that checked the same password
// only the first is made (SPEC 12.12). changed is false when the hash was
// no longer old and nothing was done.
func (s *Store) ChangePasswordEndSessions(ctx context.Context, id int64, old, hash string) (changed bool, err error) {
	err = s.inTx(ctx, "change password", func(tx *sql.Tx) error {
		swapped, err := swapPasswordHash(ctx, tx, id, old, hash)
		if err != nil || !swapped {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return fmt.Errorf("change password: end sessions: %w", err)
		}
		changed = true
		return nil
	})
	return changed, err
}

// swapPasswordHash replaces the user's hash old with hash, only while it is
// still old. swapped is false when it was not.
func swapPasswordHash(ctx context.Context, tx *sql.Tx, id int64, old, hash string) (swapped bool, err error) {
	res, err := tx.ExecContext(ctx, "UPDATE users SET password_hash = ? WHERE id = ? AND password_hash = ?", hash, id, old)
	if err != nil {
		return false, fmt.Errorf("swap password hash: %w", err)
	}
	return affected(res, "swap password hash")
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
