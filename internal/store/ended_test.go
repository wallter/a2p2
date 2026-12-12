package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// A caller that leaves during a read or a write ends it with its own
// cancellation, which callers know, not with the database's word for a
// transaction that was rolled back under it.
func TestATransactionEndedByItsCallerReportsTheCancellation(t *testing.T) {
	s, _ := openTest(t)
	defer s.Close()
	// query until the rollback that follows the cancellation has happened
	ended := func(tx *sql.Tx, cancel func()) error {
		cancel()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			var n int
			if err := tx.QueryRow(`SELECT 1`).Scan(&n); errors.Is(err, sql.ErrTxDone) {
				return err
			}
		}
		t.Error("the transaction outlived its context")
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.View(ctx, func(rd *Reader) error { return ended(rd.tx, cancel) }); !errors.Is(err, context.Canceled) {
		t.Errorf("a read: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if err := s.tx(ctx, func(tx *sql.Tx) error { return ended(tx, cancel) }); !errors.Is(err, context.Canceled) {
		t.Errorf("a write: %v", err)
	}
	if err := s.View(context.Background(), func(*Reader) error { return sql.ErrTxDone }); !errors.Is(err, sql.ErrTxDone) || errors.Is(err, context.Canceled) {
		t.Errorf("with the caller still there: %v", err)
	}
}
