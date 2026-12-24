package store

import (
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func headEpoch(i int) string { return fmt.Sprintf("%016x", 0x1000+i) }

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
	wantOutcome(t, put(t, s, extra, t0), OutcomeTooManyHeads)

	var links []core.Link
	for i, r := range firsts {
		links = append(links, core.Link{Epoch: headEpoch(i), Seq: 1, ID: r.ID()})
	}
	join := mk(t, a, core.RecordFields{Epoch: headEpoch(100), Links: links})
	wantOutcome(t, put(t, s, join, t0), OutcomeStored)
	wantOutcome(t, put(t, s, extra, t0), OutcomeStored)

	b := testKey("b")
	wantOutcome(t, put(t, s, mk(t, b, core.RecordFields{Epoch: headEpoch(0)}), t0), OutcomeStored)
}

func TestGrowingLinkedStreamsCannotPassTheHeadBound(t *testing.T) {
	t.Parallel()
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
		wantOutcome(t, put(t, s, prev, t0), OutcomeStored)
	}
	stored, refused := 0, 0
	for i, r := range firsts[:len(firsts)-1] {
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

func TestAMergeLinkingAnEarlierPositionAndTheTipOfOneStreamCoversIt(t *testing.T) {
	t.Parallel()
	seen := map[bool]bool{}
	for i := 0; len(seen) < 2 && i < 64; i++ {
		s, _ := openTest(t)
		a := testKey("a")
		e1 := mk(t, a, core.RecordFields{Epoch: headEpoch(0), Text: fmt.Sprint("one ", i)})
		e2 := mk(t, a, core.RecordFields{Epoch: headEpoch(0), Seq: 2, Prev: e1.ID(), Text: "two"})
		wantOutcome(t, put(t, s, e1, t0), OutcomeStored)
		wantOutcome(t, put(t, s, e2, t0), OutcomeStored)
		for j := 1; j < MaxHeadsPerAuthor; j++ {
			wantOutcome(t, put(t, s, mk(t, a, core.RecordFields{Epoch: headEpoch(j)}), t0), OutcomeStored)
		}
		seen[e1.ID() < e2.ID()] = true
		merge := mk(t, a, core.RecordFields{Epoch: headEpoch(50), Links: []core.Link{
			{Epoch: headEpoch(0), Seq: 1, ID: e1.ID()}, {Epoch: headEpoch(0), Seq: 2, ID: e2.ID()}}})
		wantOutcome(t, put(t, s, merge, t0), OutcomeStored)
	}
	if len(seen) < 2 {
		t.Fatalf("both orders of the two links were not reached: %v", seen)
	}
}
