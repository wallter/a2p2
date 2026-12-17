package store

import (
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func headEpoch(i int) string { return fmt.Sprintf("%016x", 0x1000+i) }

// An author's unlinked streams are heads; the seventeenth is refused with
// its own outcome and a record that links the heads it follows still fits.
func TestAnAuthorCannotHoldMoreHeadsThanAGrantCarries(t *testing.T) {
	s, _ := openTest(t)
	a := testKey("a")
	var firsts []*core.VerifiedRecord
	for i := 0; i < MaxHeadsPerAuthor; i++ {
		r := mk(t, a, core.RecordFields{Epoch: headEpoch(i)})
		firsts = append(firsts, r)
		wantOutcome(t, put(t, s, r, t0), OutcomeStored)
	}
	extra := mk(t, a, core.RecordFields{Epoch: headEpoch(99)})
	wantOutcome(t, put(t, s, extra, t0), OutcomeTooManyHeads)
	wantOutcome(t, put(t, s, extra, t0), OutcomeTooManyHeads) // still refused, nothing stored

	// a stream that links every head replaces them all
	var links []core.Link
	for i, r := range firsts {
		links = append(links, core.Link{Epoch: headEpoch(i), Seq: 1, ID: r.ID()})
	}
	join := mk(t, a, core.RecordFields{Epoch: headEpoch(100), Links: links})
	wantOutcome(t, put(t, s, join, t0), OutcomeStored)
	wantOutcome(t, put(t, s, extra, t0), OutcomeStored)

	// another author is counted on its own
	b := testKey("b")
	wantOutcome(t, put(t, s, mk(t, b, core.RecordFields{Epoch: headEpoch(0)}), t0), OutcomeStored)
}

// A chain of linked streams has one head, but growing a stream that was
// linked at its end makes it a head again: that cannot be used to pass the
// bound either.
func TestGrowingLinkedStreamsCannotPassTheHeadBound(t *testing.T) {
	s, _ := openTest(t)
	a := testKey("a")
	var firsts []*core.VerifiedRecord
	var prev *core.VerifiedRecord
	for i := 0; i <= MaxHeadsPerAuthor; i++ {
		f := core.RecordFields{Epoch: headEpoch(i)}
		if prev != nil {
			f.Links = []core.Link{{Epoch: headEpoch(i - 1), Seq: 1, ID: prev.ID()}}
		}
		prev = mk(t, a, f)
		firsts = append(firsts, prev)
		wantOutcome(t, put(t, s, prev, t0), OutcomeStored) // one head throughout
	}
	stored, refused := 0, 0
	for i, r := range firsts[:len(firsts)-1] { // each linked at its end: growing makes a head
		next := mk(t, a, core.RecordFields{Epoch: headEpoch(i), Seq: 2, Prev: r.ID(), Text: "tail"})
		switch put(t, s, next, t0) {
		case OutcomeStored:
			stored++
		case OutcomeTooManyHeads:
			refused++
		default:
			t.Fatal("unexpected outcome")
		}
	}
	if stored != MaxHeadsPerAuthor-1 || refused != 1 {
		t.Fatalf("stored %d refused %d, want %d and 1", stored, refused, MaxHeadsPerAuthor-1)
	}
}

// A home of version 25 gets the linked positions of the records it holds.
func TestTheHeadStepReadsLinksOfHeldFirstRecords(t *testing.T) {
	s, path := openTest(t)
	a := testKey("a")
	m1 := mk(t, a, core.RecordFields{Epoch: headEpoch(1)})
	m2 := mk(t, a, core.RecordFields{Epoch: headEpoch(2), Links: []core.Link{{Epoch: headEpoch(1), Seq: 1, ID: m1.ID()}}})
	wantOutcome(t, put(t, s, m1, t0), OutcomeStored)
	wantOutcome(t, put(t, s, m2, t0), OutcomeStored)
	if _, err := s.db.Exec(`UPDATE streams SET linked = 0; ALTER TABLE streams DROP COLUMN linked; PRAGMA user_version = 25`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := map[string]int{}
	rows, err := s.db.Query(`SELECT epoch, linked FROM streams`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var e string
		var l int
		rows.Scan(&e, &l)
		got[e] = l
	}
	rows.Close()
	if got[headEpoch(1)] != 1 || got[headEpoch(2)] != 0 {
		t.Fatalf("linked after the step: %v", got)
	}
}
