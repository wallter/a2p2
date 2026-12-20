package store

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestAccessLeavesHandledRecordsMissing(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	a := testKey("a")

	m := mk(t, a, core.RecordFields{Seq: 1, AskHandled: true, Text: "task"})
	h := mk(t, a, core.RecordFields{Seq: 2, Prev: m.ID(), Kind: core.KindHandled, Ref: m.ID(), Agent: "bob"})
	wantOutcome(t, put(t, s, m, t0), OutcomeStored)

	o, err := s.PutRecord(ctx, h, PutOpts{Now: t0, MayRead: false})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, o, OutcomeStored)
	wantReason(t, s, h.ID(), ReasonNotAdmitted)

	if _, err := s.ApplyLog(ctx, LogBatch{Room: testRoom, Now: t0, Access: func(*Reader) (Access, error) {
		return Access{Readable: func(author string, f core.RecordFields, id string) (TextAccess, error) {
			return TextReadable, nil
		}}, nil
	}}); err != nil {
		t.Fatal(err)
	}

	hh := held(t, s, h.ID())
	listed := false
	miss, err := s.MissingBetween(ctx, t0.Add(-time.Hour), t0.Add(time.Hour), MissingRecord{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, mr := range miss {
		if mr.ID == h.ID() {
			listed = true
		}
	}
	if _, err := s.PutRecord(ctx, h, PutOpts{Now: t0, MayRead: true}); err != nil {
		t.Fatal(err)
	}
	hh2 := held(t, s, h.ID())
	if hh2.Reason != hh.Reason {
		t.Errorf("re-sending the record changed its reason from %s to %s", hh.Reason, hh2.Reason)
	}

	if listed {
		t.Errorf("MissingBetween lists the handled record as missing text")
	}
	wantReason(t, s, h.ID(), ReasonLive)
}
