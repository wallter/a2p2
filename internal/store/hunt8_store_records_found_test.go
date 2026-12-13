package store

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// TestHuntAccessLeavesHandledRecordsMissing: a handled report stored
// not_admitted (its author's text hidden when it arrived) is turned into
// missing when the text becomes readable again, and missing can never be
// repaired for a record that has no text: repair takes a body (this kind
// never has one), while MissingBetween -- which feeds the missing-text
// alert -- keeps listing it. The model's setBody puts such a record back to
// Live (its BodyHash is hashBody(""), and mayRead does not look at kind).
func TestAccessLeavesHandledRecordsMissing(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a := testKey("a")
	// A room-wide message that asks for handled reports, and the handled
	// report for it by another agent of the same machine.
	m := mk(t, a, core.RecordFields{Seq: 1, AskHandled: true, Text: "task"})
	h := mk(t, a, core.RecordFields{Seq: 2, Prev: m.ID(), Kind: core.KindHandled, Ref: m.ID(), Agent: "bob"})
	wantOutcome(t, put(t, s, m, t0), OutcomeStored)
	// The report arrives while the machine's permission hides the author's
	// text: it is stored not_admitted, without its body.
	o, err := s.PutRecord(ctx, h, PutOpts{Now: t0, MayRead: false})
	if err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, o, OutcomeStored)
	wantReason(t, s, h.ID(), ReasonNotAdmitted)

	// The permission changes and the author's text is readable again: the
	// log batch re-decides the access, as a membership change does.
	if _, err := s.ApplyLog(ctx, LogBatch{Room: testRoom, Now: t0, Access: func(*Reader) (Access, error) {
		return Access{Readable: func(author string, f core.RecordFields, id string) (TextAccess, error) {
			return TextReadable, nil
		}}, nil
	}}); err != nil {
		t.Fatal(err)
	}

	// The record is missing, and the store says its text is missing and
	// asks any holder for it -- which no holder can give, the record having
	// no text at all.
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
	// The model's setBody leaves a record whose body is empty Live once its
	// text is readable: the report is not missing, there is no text to wait
	// for, and no reader ever waits at a handled report.
	if listed {
		t.Errorf("MissingBetween lists the handled record as missing text")
	}
	wantReason(t, s, h.ID(), ReasonLive)
}
