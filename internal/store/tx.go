package store

import (
	"context"
	"database/sql"
	"fmt"
)

// inTx runs fn in one transaction and commits it only when fn returns nil,
// so a failure part way stores nothing. fn's error is returned as it is;
// what names the work in the error of a transaction that cannot begin or
// commit.
func (s *Store) inTx(ctx context.Context, what string, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	// After a commit this does nothing.
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}
