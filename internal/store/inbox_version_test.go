package store

import (
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func TestInboxVersionKeepsDirectAndSharedChanges(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	a, b := testKey("a"), testKey("b")
	bob := core.Addressee{Node: nodeOf(b), Agent: "bob"}
	write := func(r *core.VerifiedRecord) {
		t.Helper()
		if _, err := s.Write(t.Context(), t0, func(*Reader) (*core.VerifiedRecord, error) { return r, nil }); err != nil {
			t.Fatal(err)
		}
	}
	before := s.InboxVersion("carol")
	direct := mk(t, a, core.RecordFields{To: []core.Addressee{bob}})
	write(direct)
	if s.InboxVersion("bob") != s.InboxChanges() || s.InboxVersion("carol") != before {
		t.Fatal("direct message must invalidate the recipient only")
	}
	broadcast := mk(t, a, core.RecordFields{Seq: 2, Prev: direct.ID()})
	write(broadcast)
	if s.InboxVersion("bob") != s.InboxChanges() || s.InboxVersion("carol") != s.InboxChanges() {
		t.Fatal("broadcast must invalidate both inboxes")
	}

	root := mk(t, a, core.RecordFields{Seq: 3, Prev: broadcast.ID(), To: []core.Addressee{bob}})
	reply := mk(t, b, core.RecordFields{Agent: "bob", Parent: root.ID(), Thread: root.ID()})
	wantOutcome(t, put(t, s, reply, t0), OutcomeStored)
	before = s.InboxVersion("carol")
	write(root)
	if s.InboxVersion("carol") <= before || held(t, s, reply.ID()).Effect != EffectOK {
		t.Fatal("resolving an older reply must invalidate all inboxes")
	}
}

func TestInboxVersionCollisionInvalidatesBothLabels(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)

	labels := make(map[*atomic.Int64]string)
	var x, y string
	for i := 0; i <= len(s.inboxLabels); i++ {
		x = "reader-" + strconv.Itoa(i)
		slot := s.inboxSlot(x)
		if y = labels[slot]; y != "" {
			break
		}
		labels[slot] = x
	}
	before := s.InboxVersion(y)
	if _, err := s.SetLevels(t.Context(), x, []string{testRoom}, LevelAddressed, func(*Reader, string) ([]string, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if s.InboxVersion(y) <= before || s.InboxVersion(x) != s.InboxVersion(y) {
		t.Fatal("a collision must invalidate both inboxes")
	}
}

func TestInboxChangesTracksGapHints(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	peer, author := nodeOf(testKey("peer")), nodeOf(testKey("author"))
	for i, n := range []int64{3, 3, 5, 2, 0} {
		before := s.InboxChanges()
		report := map[string]int64{}
		if n > 0 {
			report[epochN(0)] = n
		}
		noteKnown(t, s, peer, author, report, t0.Add(time.Duration(i)*time.Second))
		if changed := before != s.InboxChanges(); changed != (i != 1) {
			t.Fatalf("report %d (position %d): inbox version changed = %t", i, n, changed)
		}
	}
}
