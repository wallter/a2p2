package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestAReadWhoseContextEndsBetweenNextAndScanReportsTheContextError(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	k := testKey("rc")
	prev := ""
	for i := range 3 {
		r := mk(t, k, core.RecordFields{Seq: int64(i + 1), Prev: prev, Text: strings.Repeat("x", 2048)})
		wantOutcome(t, put(t, s, r, t0), OutcomeStored)
		prev = r.ID()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := s.View(ctx, func(rd *Reader) error {
		rows, err := rd.tx.Query(`SELECT id FROM records WHERE room = ?`, testRoom)
		if err != nil {
			return err
		}
		defer rows.Close()
		if !rows.Next() {
			t.Fatal("no rows")
		}
		cancel()
		time.Sleep(50 * time.Millisecond)
		var id string
		serr := rows.Scan(&id)
		if serr == nil || !isRowsClosed(serr) {
			t.Fatalf("database/sql no longer reports a scan of rows closed by their context as %q: %v", rowsClosedText, serr)
		}
		return serr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("View returned %v, want the context error", err)
	}
}

func TestARowsClosedErrorWithALiveContextIsNotHidden(t *testing.T) {
	t.Parallel()
	err := errors.New(rowsClosedText)
	if got := endedBy(t.Context(), err); got != err {
		t.Fatalf("got %v", got)
	}
}
