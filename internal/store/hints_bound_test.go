package store

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestPeerReportOfManyUnknownEpochsKeepsABoundedNumberOfStreamsAndNoneAfterItStops(t *testing.T) {
	s, _ := openTest(t)
	victim, liar := nodeOf(testKey("victim")), nodeOf(testKey("liar"))
	fake := map[string]int64{}
	for i := range 1000 {
		fake[epochN(i)] = 5
	}
	noteKnown(t, s, liar, victim, fake, t0)
	if n := len(streamsOf(t, s)); n != MaxHintedStreams {
		t.Fatalf("%d streams kept from one report of 1000 epochs, want %d", n, MaxHintedStreams)
	}

	more := map[string]int64{}
	for i := 1000; i < 2000; i++ {
		more[epochN(i)] = 5
	}
	for e, c := range fake {
		more[e] = c
	}
	noteKnown(t, s, liar, victim, more, t0.Add(time.Minute))
	if n := len(streamsOf(t, s)); n != MaxHintedStreams {
		t.Fatalf("%d streams after a second report, want %d", n, MaxHintedStreams)
	}
	noteKnown(t, s, liar, victim, map[string]int64{}, t0.Add(2*time.Minute))
	if ss := streamsOf(t, s); len(ss) != 0 {
		t.Fatalf("%d streams left after the peer stopped naming them, want none: %+v", len(ss), ss[0])
	}
}

func TestPeerReportOfARealStreamIsKeptAndAHeldStreamStaysWhenNoLongerReported(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	a := testKey("a")
	author, p1, p2 := nodeOf(a), nodeOf(testKey("p1")), nodeOf(testKey("p2"))
	m1 := mk(t, a, core.RecordFields{})
	wantOutcome(t, put(t, s, m1, t0), OutcomeStored)
	fill := map[string]int64{"00000000000000e1": 3}
	for i := range 2 * MaxHintedStreams {
		fill[epochN(i)] = 1
	}
	noteKnown(t, s, p1, author, fill, t0)
	noteKnown(t, s, p2, author, map[string]int64{"00000000000000e2": 4}, t0)
	var held, e2 *Stream
	ss := streamsOf(t, s)
	for i := range ss {
		switch ss[i].Epoch {
		case "00000000000000e1":
			held = &ss[i]
		case "00000000000000e2":
			e2 = &ss[i]
		}
	}
	if held == nil || held.Contig != 1 || held.Known != 3 {
		t.Fatalf("held stream %+v, want contig 1 known 3", held)
	}
	if e2 == nil || e2.Contig != 0 || e2.Known != 4 {
		t.Fatalf("stream known from a second peer %+v, want known 4", e2)
	}
	noteKnown(t, s, p1, author, map[string]int64{}, t0.Add(time.Minute))
	ss = streamsOf(t, s)
	if len(ss) != 2 || ss[0].Epoch != "00000000000000e1" || ss[0].Contig != 1 || ss[0].Known != 0 ||
		ss[1].Epoch != "00000000000000e2" || ss[1].Known != 4 {
		t.Fatalf("after the first peer stopped: %+v", ss)
	}
}

func TestStreamRowsHintedBeyondTheBoundBeforeItStillLoadAndAreDroppedWhenNoLongerReported(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	author, peer := nodeOf(testKey("a")), nodeOf(testKey("p"))
	for i := range 3 * MaxHintedStreams {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO streams (room, author, epoch, contig, known, known_at, known_from)
			VALUES (?,?,?,0,7,?,?)`, testRoom, author, epochN(i), ms(t0), peer); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(streamsOf(t, s)); n != 3*MaxHintedStreams {
		t.Fatalf("%d streams, want %d", n, 3*MaxHintedStreams)
	}
	noteKnown(t, s, peer, author, map[string]int64{epochN(0): 9}, t0.Add(time.Minute))
	ss := streamsOf(t, s)
	if len(ss) != 1 || ss[0].Known != 9 {
		t.Fatalf("after a report of one: %+v", ss)
	}
}

func TestTwoPeersHandingHintsBackAndForthKeepABoundedNumberOfStreams(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	victim := nodeOf(testKey("victim"))
	seeder, claimer := nodeOf(testKey("seeder")), nodeOf(testKey("claimer"))
	claimed := map[string]int64{}
	for round := range 10 {
		seed := map[string]int64{}
		for i := range MaxHintedStreams {
			seed[epochN(round*MaxHintedStreams+i)] = 5
		}
		noteKnown(t, s, seeder, victim, seed, t0.Add(time.Duration(round)*time.Minute))
		for e := range seed {
			claimed[e] = 6
		}
		noteKnown(t, s, claimer, victim, claimed, t0.Add(time.Duration(round)*time.Minute+time.Second))
	}
	if n := len(streamsOf(t, s)); n > 2*MaxHintedStreams {
		t.Fatalf("%d streams after ten rounds of two peers, want at most %d", n, 2*MaxHintedStreams)
	}

	noteKnown(t, s, claimer, victim, map[string]int64{}, t0.Add(time.Hour))
	noteKnown(t, s, seeder, victim, map[string]int64{}, t0.Add(time.Hour))
	if ss := streamsOf(t, s); len(ss) != 0 {
		t.Fatalf("%d streams left after both peers stopped, want none", len(ss))
	}
}

func TestAHigherReportFromAnotherPeerRaisesAKnownPosition(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	author, p1, p2 := nodeOf(testKey("a")), nodeOf(testKey("p1")), nodeOf(testKey("p2"))
	noteKnown(t, s, p1, author, map[string]int64{"00000000000000e1": 3}, t0)
	noteKnown(t, s, p2, author, map[string]int64{"00000000000000e1": 7}, t0.Add(time.Minute))
	noteKnown(t, s, p1, author, map[string]int64{"00000000000000e1": 2}, t0.Add(2*time.Minute))
	ss := streamsOf(t, s)
	if len(ss) != 1 || ss[0].Known != 7 {
		t.Fatalf("streams %+v, want one known at 7", ss)
	}
}
