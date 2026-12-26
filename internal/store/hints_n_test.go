package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func observeAuthor(t *testing.T, s *Store, peer, author string, known map[string]int64, at time.Time) {
	t.Helper()
	detail := []wire.StreamDetail{}
	for e, c := range known {
		detail = append(detail, wire.StreamDetail{E: e, C: c})
	}
	observeWhole(t, s, peer, []Observation{{Author: author, Digest: fmt.Sprint(known), Detail: detail}},
		map[string]map[string]int64{author: known}, at)
}

func TestAPeerThatRaisesAndThenDropsAnotherPeersHintLeavesThatPeersReport(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	author, honest, hostile := nodeOf(testKey("a")), nodeOf(testKey("honest")), nodeOf(testKey("hostile"))
	const e = "00000000000000e1"
	observeAuthor(t, s, honest, author, map[string]int64{e: 5}, t0)
	observeAuthor(t, s, hostile, author, map[string]int64{e: 9}, t0.Add(time.Minute))
	if ss := streamsOf(t, s); len(ss) != 1 || ss[0].Known != 9 {
		t.Fatalf("after the higher report: %+v, want known 9", ss)
	}
	observeAuthor(t, s, hostile, author, map[string]int64{}, t0.Add(2*time.Minute))
	ss := streamsOf(t, s)
	if len(ss) != 1 || ss[0].Known != 5 || !ss[0].KnownAt.Equal(t0) {
		t.Fatalf("after the hostile peer dropped the stream: %+v, want the honest report (known 5 at %v)", ss, t0)
	}
	observeAuthor(t, s, hostile, author, map[string]int64{e: 9}, t0.Add(3*time.Minute))
	observeAuthor(t, s, hostile, author, map[string]int64{e: 1}, t0.Add(4*time.Minute))
	if ss := streamsOf(t, s); len(ss) != 1 || ss[0].Known != 5 {
		t.Fatalf("after the hostile peer lowered the stream: %+v, want known 5", ss)
	}
	observeAuthor(t, s, hostile, author, map[string]int64{e: 9}, t0.Add(5*time.Minute))
	observeWhole(t, s, hostile, nil, nil, t0.Add(6*time.Minute))
	if ss := streamsOf(t, s); len(ss) != 1 || ss[0].Known != 5 {
		t.Fatalf("after a whole report without the author: %+v, want known 5", ss)
	}

	observeAuthor(t, s, honest, author, map[string]int64{}, t0.Add(7*time.Minute))
	if ss := streamsOf(t, s); len(ss) != 0 {
		t.Fatalf("after the honest peer stopped naming the stream: %+v, want none", ss)
	}
}

func TestAHintNoOtherPeerReportsIsStillLoweredAndDroppedByItsPeer(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	author, p1, p2 := nodeOf(testKey("a")), nodeOf(testKey("p1")), nodeOf(testKey("p2"))
	const e, f = "00000000000000e1", "00000000000000e2"
	observeAuthor(t, s, p1, author, map[string]int64{e: 5}, t0)
	observeAuthor(t, s, p2, author, map[string]int64{f: 3}, t0)
	observeAuthor(t, s, p1, author, map[string]int64{e: 2}, t0.Add(time.Minute))
	got := map[string]int64{}
	for _, st := range streamsOf(t, s) {
		got[st.Epoch] = st.Known
	}
	if got[e] != 2 || got[f] != 3 {
		t.Fatalf("after a lower report: %v, want %s at 2 and %s at 3", got, e, f)
	}
	observeAuthor(t, s, p1, author, map[string]int64{}, t0.Add(2*time.Minute))
	ss := streamsOf(t, s)
	if len(ss) != 1 || ss[0].Epoch != f || ss[0].Known != 3 {
		t.Fatalf("after the peer stopped naming its stream: %+v, want only %s at 3", ss, f)
	}
}

func noteKnown(t *testing.T, s *Store, peer, author string, known map[string]int64, at time.Time) {
	t.Helper()
	if _, err := s.Exchange(context.Background(), testRoom, 0, func(tx *Tx) error {
		return tx.NoteKnown(testRoom, peer, author, known, at)
	}); err != nil {
		t.Fatal(err)
	}
}

func streamsOf(t *testing.T, s *Store) []Stream {
	t.Helper()
	var ss []Stream
	if err := s.View(context.Background(), func(rd *Reader) (err error) { ss, err = rd.Streams(testRoom); return err }); err != nil {
		t.Fatal(err)
	}
	return ss
}

func epochN(i int) string { return fmt.Sprintf("%016x", i+1) }

func observeWhole(t *testing.T, s *Store, peer string, rows []Observation, hints map[string]map[string]int64, at time.Time) {
	t.Helper()
	if _, err := s.Exchange(context.Background(), testRoom, 0, func(tx *Tx) error {
		if err := tx.Observe(testRoom, peer, at, rows); err != nil {
			return err
		}
		for a, k := range hints {
			if err := tx.NoteKnown(testRoom, peer, a, k, at); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAWholeReportThatLeavesAnAuthorOutDropsThePeersHintsForIt(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	a := testKey("a")
	author, other, peer, p2 := nodeOf(a), nodeOf(testKey("o")), nodeOf(testKey("p")), nodeOf(testKey("p2"))
	held := mk(t, a, core.RecordFields{})
	wantOutcome(t, put(t, s, held, t0), OutcomeStored)
	heldEpoch := streamsOf(t, s)[0].Epoch
	fake := map[string]int64{heldEpoch: 4}
	for i := range 5 {
		fake[epochN(i)] = 5
	}
	observeWhole(t, s, peer, []Observation{{Author: author, Digest: "d", Detail: []wire.StreamDetail{{E: heldEpoch, C: 4}}},
		{Author: other, Digest: "d2", Detail: []wire.StreamDetail{{E: "00000000000000e9", C: 2}}}},
		map[string]map[string]int64{author: fake, other: {"00000000000000e9": 2}}, t0)
	noteKnown(t, s, p2, author, map[string]int64{"00000000000000e2": 3}, t0)
	if n := len(streamsOf(t, s)); n != 8 {
		t.Fatalf("%d streams before, want 8", n)
	}

	observeWhole(t, s, peer, []Observation{{Author: other, Digest: "d2", Detail: []wire.StreamDetail{{E: "00000000000000e9", C: 2}}}},
		map[string]map[string]int64{other: {"00000000000000e9": 2}}, t0.Add(time.Minute))
	got := map[string]Stream{}
	for _, st := range streamsOf(t, s) {
		got[st.Author+"/"+st.Epoch] = st
	}
	if len(got) != 3 {
		t.Fatalf("streams after the author was left out: %+v", got)
	}
	if st := got[author+"/"+heldEpoch]; st.Contig != 1 || st.Known != 0 {
		t.Fatalf("held stream %+v, want contig 1 and no known position", st)
	}
	if st := got[author+"/00000000000000e2"]; st.Known != 3 {
		t.Fatalf("another peer's hint %+v, want kept", st)
	}
	if st := got[other+"/00000000000000e9"]; st.Known != 2 {
		t.Fatalf("hint for an author still reported %+v, want kept", st)
	}
}

func observeDetail(t *testing.T, s *Store, peer, author string, known map[string]int64, at time.Time) {
	t.Helper()
	var d []wire.StreamDetail
	for e, c := range known {
		d = append(d, wire.StreamDetail{E: e, C: c})
	}
	if _, err := s.Exchange(context.Background(), testRoom, 0, func(tx *Tx) error {
		if err := tx.ObservePart(testRoom, peer, at, []Observation{{Author: author, Detail: d}}); err != nil {
			return err
		}
		return tx.NoteKnown(testRoom, peer, author, known, at)
	}); err != nil {
		t.Fatal(err)
	}
}

func dropReports(t *testing.T, s *Store, members []string, before time.Time) {
	t.Helper()
	if _, err := s.Exchange(context.Background(), testRoom, 0, func(tx *Tx) error {
		return tx.DropReports(testRoom, members, before)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHintsOfAPeerNoLongerAMemberOrSilentGoAndAMembersStay(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	a := testKey("a")
	author := nodeOf(a)
	gone, stale, live := nodeOf(testKey("gone")), nodeOf(testKey("stale")), nodeOf(testKey("live"))
	m1 := mk(t, a, core.RecordFields{})
	wantOutcome(t, put(t, s, m1, t0), OutcomeStored)
	observeDetail(t, s, gone, author, map[string]int64{"00000000000000e1": 3, epochN(1): 2, epochN(2): 2}, t0)
	observeDetail(t, s, stale, author, map[string]int64{epochN(3): 2}, t0)
	observeDetail(t, s, live, author, map[string]int64{epochN(4): 2, epochN(2): 1}, t0.Add(48*time.Hour))
	dropReports(t, s, []string{author, stale, live}, t0.Add(24*time.Hour))
	got := map[string]Stream{}
	for _, st := range streamsOf(t, s) {
		got[st.Epoch] = st
	}
	if h := got["00000000000000e1"]; h.Contig != 1 || h.Known != 0 {
		t.Errorf("held stream %+v, want contig 1 known 0", h)
	}
	for _, e := range []string{epochN(1), epochN(3)} {
		if _, ok := got[e]; ok {
			t.Errorf("hint %s kept", e)
		}
	}
	if h, ok := got[epochN(2)]; !ok || h.Known != 1 {
		t.Errorf("a live member's report of a stream %+v, want known 1", h)
	}
	if _, ok := got[epochN(4)]; !ok {
		t.Error("a live member's hint went")
	}
	var obs []Observation
	if err := s.View(context.Background(), func(rd *Reader) (err error) { obs, err = rd.Observed(testRoom, gone); return err }); err != nil || len(obs) != 0 {
		t.Fatalf("observed rows of a peer no longer a member: %+v %v", obs, err)
	}
}
