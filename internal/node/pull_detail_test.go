package node

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAnAuthorWhoseDetailCannotFitIsSkippedAsTooLarge(t *testing.T) {
	a, b, _, room := pairWithHistory(t)
	for i := 0; i < 12; i++ {
		a.send(room, "alice", "x")
		a.restartP()
	}
	b.mustPull(room, a, PullOpts{})
	a.send(room, "alice", "y")
	defer func(v int) { maxRequestBytes = v }(maxRequestBytes)
	maxRequestBytes = 4*wireMargin + 500
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil || st.TooLarge == 0 {
		t.Fatalf("pull: %+v %v", st, err)
	}
}

func TestABlockedStreamDoesNotHoldBackTheOthersInItsChunk(t *testing.T) {
	t.Parallel()
	clock, bclock := lclock(), lclock()
	net := newMemNet()
	a := newPNode(t, net, "a", newLNode(t, "a", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", bclock))
	room := a.create("team")

	name := ""
	for i := 0; name == ""; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("rooms test c%d", i)))
		if derive(seed[:]).NodeID() < a.id {
			name = fmt.Sprintf("c%d", i)
		}
	}
	ahead := newLNode(t, name, clock)
	for _, n := range []*lnode{b.lnode, ahead} {
		a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "x", History: true})
	}
	for _, n := range []*lnode{b.lnode, ahead} {
		n.pin(room, a.lnode)
		n.pull(room, a.lnode)
	}
	a.register("alice")
	var ids []string
	for i := 0; i < 4; i++ {
		ids = append(ids, a.send(room, "alice", "now"))
	}
	*clock = clock.Add(30 * time.Hour)
	ahead.register("carol")
	ahead.send(room, "carol", "from the future")
	for _, r := range ahead.records(room) {
		if out := a.take(r); out != store.OutcomeStored {
			t.Fatalf("a takes %s: %s", r.ID(), out)
		}
	}
	a.x.pageLimit = 1
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil {
		t.Fatalf("pull: %+v %v", st, err)
	}
	for _, id := range ids {
		if _, ok := b.held(room, id); !ok {
			t.Fatalf("a's stream was held back by the refused one: %+v", st)
		}
	}
}

func epochAuthors(t *testing.T, a *pnode, room string, counts ...int) [][]string {
	t.Helper()
	var keys []*core.PrivateKey
	for i := range counts {
		seed := sha256.Sum256([]byte(fmt.Sprintf("fix3 %d", i)))
		k := derive(seed[:])
		keys = append(keys, k)
		a.change(room, Change{Kind: core.EntryAdd, Target: k.NodeID(),
			Name: fmt.Sprintf("e%02d", i), History: true})
	}
	out := make([][]string, len(counts))
	for i, n := range counts {
		var prev string
		for j := 0; j < n; j++ {
			f := core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 1+j), Seq: 1, Kind: core.KindMessage,
				Agent: "agent", Text: "x", Created: *a.clock}
			if j > 0 {
				f.Links = []core.Link{{Epoch: fmt.Sprintf("%016x", j), Seq: 1, ID: prev}}
			}
			r, err := core.NewRecord(keys[i], f)
			if err != nil {
				t.Fatal(err)
			}
			v, err := r.Verified(testKeys)
			if err != nil {
				t.Fatal(err)
			}
			if out := a.take(v); out != store.OutcomeStored {
				t.Fatalf("take: %s", out)
			}
			prev = v.ID()
			out[i] = append(out[i], v.ID())
		}
	}
	return out
}

func TestServerDetailThatDoesNotFitIsAskedAgainAndTooLargeIsSkipped(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	counts := []int{700}
	for i := 0; i < 16; i++ {
		counts = append(counts, 10)
	}
	byAuthor := epochAuthors(t, a, room, counts...)
	big := byAuthor[0]
	var ids []string
	for _, xs := range byAuthor[1:] {
		ids = append(ids, xs...)
	}
	b.pull(room, a.lnode)
	maxResponseBytes := 24 << 10
	a.x.maxResponseBytes = maxResponseBytes
	b.x.maxResponseBytes = maxResponseBytes
	b.x.maxRequests = 1000
	l := capture(net)
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil {
		t.Fatalf("pull: %+v %v", st, err)
	}
	for _, rb := range net.respBytes {
		if rb > maxResponseBytes {
			t.Fatalf("a response of %d bytes", rb)
		}
	}
	for _, id := range ids {
		if _, ok := b.held(room, id); !ok {
			t.Fatalf("not all taken: %+v", st)
		}
	}
	if _, ok := b.held(room, big[0]); ok || st.TooLarge == 0 {
		t.Fatalf("the oversized author: %+v", st)
	}
	short := false
	for i, q := range l.reqs {
		if q.Detail != nil && len(l.resps[i].Detail) < len(q.Detail) {
			short = true
		}
	}
	if !short {
		t.Fatal("no response left detail out")
	}
}

func TestAfterARotatedStartACutDetailAnswerAsksAgainForExactlyTheAuthorsLeftOut(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	counts := make([]int, 16)
	for i := range counts {
		counts[i] = 12
	}
	byAuthor := epochAuthors(t, a, room, counts...)
	var authors []string
	for i := range counts {
		seed := sha256.Sum256([]byte(fmt.Sprintf("fix3 %d", i)))
		authors = append(authors, derive(seed[:]).NodeID())
	}
	slices.Sort(authors)
	b.x.budget = newPullBudget(1e6, 1e6)
	b.pull(room, a.lnode)
	maxResponseBytes := 15 << 10
	a.x.maxResponseBytes = maxResponseBytes
	b.x.maxResponseBytes = maxResponseBytes
	b.x.maxRequests = 1000
	b.x.setResume(room, a.id, authors[15])
	l := capture(net)
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil {
		t.Fatalf("pull: %+v %v", st, err)
	}
	if st.TooLarge != 0 {
		t.Fatalf("an author counted too large: %+v", st)
	}
	for _, xs := range byAuthor {
		for _, id := range xs {
			if _, ok := b.held(room, id); !ok {
				t.Fatalf("not all taken: %+v", st)
			}
		}
	}
	cut, rotated := false, false
	for i, q := range l.reqs {
		if q.Detail == nil {
			continue
		}
		keys := slices.Sorted(maps.Keys(q.Detail))
		if !rotated {
			rotated = keys[0] == authors[15]
		}
		answered := l.resps[i].Detail
		if len(answered) == 0 || len(answered) >= len(keys) || i+1 >= len(l.reqs) {
			continue
		}
		cut = true
		for _, k := range keys[:len(answered)] {
			if _, ok := answered[k]; !ok {
				t.Fatalf("the answer left out %s, one of the first %d in sorted order", k, len(answered))
			}
		}

		next := slices.Sorted(maps.Keys(l.reqs[i+1].Detail))
		if l.reqs[i+1].Detail != nil && !slices.Equal(next, keys[:len(answered)]) && !slices.Equal(next, keys[len(answered):]) {
			t.Fatalf("after a cut answer to %d authors (%d answered) the next request asks for %v", len(keys), len(answered), next)
		}
	}
	if !cut || !rotated {
		t.Fatalf("no cut answer (%v) or no rotated start (%v): the test shows nothing", cut, rotated)
	}
}

func TestABlockedStreamDoesNotHoldBackTheSameAuthorsOtherStream(t *testing.T) {
	t.Parallel()
	a, b, _, room, aclock, _ := pairWithClocks(t)
	seed := sha256.Sum256([]byte("fix3 two streams"))
	k := derive(seed[:])
	a.change(room, Change{Kind: core.EntryAdd, Target: k.NodeID(), Name: "two", History: true})
	b.pull(room, a.lnode)
	start := *aclock
	*aclock = start.Add(30 * time.Hour)
	write := func(epoch string, seq int64, prev string, at time.Time) string {
		f := core.RecordFields{Room: room, Epoch: epoch, Seq: seq, Prev: prev, Kind: core.KindMessage,
			Agent: "agent", Text: "x", Created: at}
		r, err := core.NewRecord(k, f)
		if err != nil {
			t.Fatal(err)
		}
		v, err := r.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if out := a.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
		return v.ID()
	}
	e1 := write("0000000000000001", 1, "", start)
	write("0000000000000001", 2, e1, start.Add(30*time.Hour))
	var later []string
	prev := ""
	for i := int64(1); i <= 3; i++ {
		prev = write("0000000000000002", i, prev, start)
		later = append(later, prev)
	}
	a.x.pageLimit = 1
	st, err := b.pullFrom(room, a, PullOpts{})
	if err != nil {
		t.Fatalf("pull: %+v %v", st, err)
	}
	if _, ok := b.held(room, e1); !ok {
		t.Fatalf("the first stream's first record: %+v", st)
	}
	for _, id := range later {
		if _, ok := b.held(room, id); !ok {
			t.Fatalf("the second stream was held back by the first: %+v", st)
		}
	}
}
