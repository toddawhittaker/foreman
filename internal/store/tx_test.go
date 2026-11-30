package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// A transaction's work is kept only when all of it succeeds: an error from
// any step leaves the database as it was (SPEC 5.3, 12.12).
func TestInTxKeepsAllOrNothing(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.SetActiveWorld(ctx, "base", t0); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := s.inTx(ctx, "test", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM active_worlds"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the step's own error", err)
	}
	if id, ok, err := s.ActiveWorld(ctx); err != nil || !ok || id != "base" {
		t.Fatalf("after a failed step the active world is %q, %v, %v; want base kept", id, ok, err)
	}
	if err := s.inTx(ctx, "test", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM active_worlds")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ActiveWorld(ctx); ok {
		t.Error("a transaction that succeeded was not kept")
	}
}

// A transaction that cannot start names the work it was for.
func TestInTxNamesTheWorkWhenItCannotStart(t *testing.T) {
	s, _ := openTemp(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.inTx(ctx, "set things", func(*sql.Tx) error { t.Fatal("ran under a cancelled context"); return nil })
	if err == nil || !strings.HasPrefix(err.Error(), "set things: ") {
		t.Errorf("err = %v", err)
	}
}
