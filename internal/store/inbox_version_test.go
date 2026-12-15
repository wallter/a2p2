package store

import (
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// Requirements: U4
func TestInboxVersionKeepsDirectAndSharedChanges(t *testing.T) {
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
	// A direct message can also resolve a previously stored reply.
	root := mk(t, a, core.RecordFields{Seq: 3, Prev: broadcast.ID(), To: []core.Addressee{bob}})
	reply := mk(t, b, core.RecordFields{Agent: "bob", Parent: root.ID(), Thread: root.ID()})
	wantOutcome(t, put(t, s, reply, t0), OutcomeStored)
	before = s.InboxVersion("carol")
	write(root)
	if s.InboxVersion("carol") <= before || held(t, s, reply.ID()).Effect != EffectOK {
		t.Fatal("resolving an older reply must invalidate all inboxes")
	}
}

// Requirements: U4
func TestInboxVersionCollisionInvalidatesBothLabels(t *testing.T) {
	s, _ := openTest(t)
	// Exercise a real collision without depending on a particular hash.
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
	if err := s.SetLevel(t.Context(), x, testRoom, func(*Reader) (LevelPlan, error) { return LevelPlan{Level: LevelAddressed}, nil }); err != nil {
		t.Fatal(err)
	}
	if s.InboxVersion(y) <= before || s.InboxVersion(x) != s.InboxVersion(y) {
		t.Fatal("a collision must invalidate both inboxes")
	}
}
