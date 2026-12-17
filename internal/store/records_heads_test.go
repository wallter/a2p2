package store

import (
	"context"
	"fmt"
	"strings"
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

// A first record may link an earlier position and the tip of one stream.
// The tip decides whether the stream stops being a head, whichever of the
// two links sorts first.
func TestAMergeLinkingAnEarlierPositionAndTheTipOfOneStreamCoversIt(t *testing.T) {
	seen := map[bool]bool{} // the earlier position's id sorts first, or not
	for i := 0; len(seen) < 2 && i < 64; i++ {
		s, _ := openTest(t)
		a := testKey("a")
		e1 := mk(t, a, core.RecordFields{Epoch: headEpoch(0), Text: fmt.Sprint("one ", i)})
		e2 := mk(t, a, core.RecordFields{Epoch: headEpoch(0), Seq: 2, Prev: e1.ID(), Text: "two"})
		wantOutcome(t, put(t, s, e1, t0), OutcomeStored)
		wantOutcome(t, put(t, s, e2, t0), OutcomeStored)
		for j := 1; j < MaxHeadsPerAuthor; j++ { // 16 heads with the first stream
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

// The step from 25 reads the links of many first records in one pass.
func TestTheHeadStepOfAHomeWithTenThousandStreamsIsOnePass(t *testing.T) {
	s, path := openTest(t)
	const n = 10000
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		hdr := fmt.Sprintf(`{"seq":1,"links":[{"epoch":"%016x","seq":1,"id":"x"}]}`, i)
		if i == 0 {
			hdr = `{"seq":1}`
		}
		if _, err := tx.Exec(`INSERT INTO records (room, id, author, epoch, seq, kind, ref, parent, thread, agent, created, hdr, sig, body, reason, effect)
			VALUES (?,?,?,?,1,'message','','','','',0,?,x'00',NULL,'live','')`,
			testRoom, fmt.Sprint("id", i), "a", fmt.Sprintf("%016x", i+1), hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO streams (room, author, epoch, contig) VALUES (?,?,?,1)`,
			testRoom, "a", fmt.Sprintf("%016x", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`ALTER TABLE streams DROP COLUMN linked`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`PRAGMA user_version = 25`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	// One pass: the links are grouped once and each stream is found by its
	// key. A wall-clock bound would fail under the race detector, which
	// slows the pure-Go SQLite many times over.
	rows, err := s2.db.Query("EXPLAIN QUERY PLAN " + headsStep[strings.Index(headsStep, "WITH"):])
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	rows.Close()
	joined := strings.Join(plan, "; ")
	if !strings.Contains(joined, "MATERIALIZE") || !strings.Contains(joined, "SEARCH streams USING") || strings.Contains(joined, "CORRELATED") {
		t.Fatalf("the step is not one pass: %s", joined)
	}
	var linked int
	if err := s2.db.QueryRow(`SELECT count(*) FROM streams WHERE linked = 1`).Scan(&linked); err != nil || linked != n-1 {
		t.Fatalf("streams linked: %d %v, want %d", linked, err, n-1)
	}
}

// A home of schema 25 that holds more heads of one author than the bound
// (the bound is new at 26) keeps them through the step; they are not
// dropped, and the new bound refuses only further growth.
func TestAHomeOfVersion25WithManyHeadsKeepsThemThroughTheStep(t *testing.T) {
	s, path := openTest(t)
	a := testKey("a")
	const heads = 101
	_, err := s.Exchange(context.Background(), testRoom, 0, func(tx *Tx) error {
		tx.DeferHeads(true)
		defer tx.DeferHeads(false)
		for i := 0; i < heads; i++ {
			r := mk(t, a, core.RecordFields{Epoch: headEpoch(i)})
			out, err := tx.PutRecordPlanned(r, 0, func(*Reader) (RecordPlan, error) { return RecordPlan{Now: t0}, nil })
			if err != nil || out != OutcomeStored {
				return fmt.Errorf("put: %s %v", out, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE streams DROP COLUMN linked; PRAGMA user_version = 25`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var n int
	if err := s2.db.QueryRow(`SELECT count(*) FROM streams WHERE contig > 0 AND linked <> contig`).Scan(&n); err != nil || n != heads {
		t.Fatalf("heads after the step: %d %v, want %d", n, err, heads)
	}
	wantOutcome(t, put(t, s2, mk(t, a, core.RecordFields{Epoch: headEpoch(500)}), t0), OutcomeTooManyHeads)
}
