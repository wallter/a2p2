package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAnOverlappingWaitDoesNotPutAnOlderBaseBackAndPushAgain(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	var q wire.PullRequest
	net.tamperReq = func(_, _ string, r *wire.PullRequest) {
		if r.WaitMS > 0 {
			q = *r
		}
	}
	built, goOn := make(chan struct{}), make(chan struct{})
	type result struct {
		r   *wire.PullResponse
		err error
	}
	second := make(chan result, 1)
	if st, err := waitedPull(t, a, b, room, func() {
		a.x.OnContact = func(string) { close(built); <-goOn }
		go func() {
			r, err := a.x.Serve(context.Background(), b.id, &q)
			second <- result{r, err}
		}()
		<-built
		a.send(room, "alice", "once")
	}); err != nil || st.Stored != 1 || st.Requests != 1 {
		t.Fatalf("the first wait: %+v %v, want a push", st, err)
	}
	close(goOn)
	if got := <-second; got.err != nil || got.r.Pushed() || got.r.Digests == nil {
		t.Fatalf("the second wait: %+v %v, want only what differs", got.r, got.err)
	}
}

func TestAPushCutAtThePageLimitOfTheServerIsMadeGoodByAnOrdinaryRound(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	a.x.pageLimit = 1
	var first, second string
	a.x.atRelease = func(r, _ string, _ *wire.PullRequest) {
		a.x.atRelease = nil
		second = a.send(r, "alice", "2")
	}
	st, err := waitedPull(t, a, b, room, func() { first = a.send(room, "alice", "1") })
	if err != nil || st.Stored != 2 || !st.Closed {
		t.Fatalf("%+v %v, want both records and the exchange closed", st, err)
	}
	if len(got.pushed) != 1 || len(got.pushed[0]) != 1 || got.pushed[0][0] != first || got.digests == 0 {
		t.Fatalf("answers %+v, want one push of the first record and then an ordinary round", got)
	}
	if h, ok := b.held(room, second); !ok || h.Reason != store.ReasonLive {
		t.Fatalf("b holds the second record as %+v %v", h, ok)
	}
}

func TestPeersThatNeedNothingShareOneSummaryUntilTheyLeave(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	a.send(room, "alice", "before")
	for _, n := range []*pnode{b, c} {
		n.mustPull(room, a, PullOpts{})
		if _, err := waitedPull(t, a, n, room, func() { a.send(room, "alice", "x") }); err != nil {
			t.Fatal(err)
		}
	}
	b.mustPull(room, a, PullOpts{})
	if _, err := waitedPull(t, a, b, room, func() {
		if kb, kc := a.x.known[[2]string{room, b.id}], a.x.known[[2]string{room, c.id}]; kb.held == nil || kb.held != kc.held {
			t.Errorf("two peers with the same state: %p and %p, want one summary", kb.held, kc.held)
		}
		a.send(room, "alice", "y")
	}); err != nil {
		t.Fatal(err)
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	a.x.tidy(context.Background())
	if _, ok := a.x.known[[2]string{room, c.id}]; ok || len(a.x.known) != 1 {
		t.Fatalf("%d peers are remembered after one left, want 1", len(a.x.known))
	}
}

func TestAWaitWhoseBaseWasDroppedForMemoryIsAnsweredByAnOrdinaryRound(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	st, err := waitedPull(t, a, b, room, func() {
		a.x.mu.Lock()
		a.x.trimPushMemory(0)
		a.x.mu.Unlock()
		a.send(room, "alice", "x")
	})
	if err != nil || len(got.pushed) != 0 || st.Stored != 1 || !st.Closed {
		t.Fatalf("%+v %v, answers %+v; want the record without a push", st, err, got)
	}
}

func TestThePushMemoryDropsWhatWasNotUsedForLongest(t *testing.T) {
	t.Parallel()
	a, _, _, room := pairWithHistory(t)
	state := func(digest string) summary {
		return summary{authors: []string{a.id}, digests: map[string]string{a.id: digest},
			detail: map[string][]wire.StreamDetail{a.id: {{E: "e", C: 9, NB: make([]int64, 1000)}}}}
	}
	a.x.remember(room, "p1", "s", state("old"))
	a.x.remember(room, "p2", "s", state("middle"))
	a.x.remember(room, "p3", "s", state("middle"))
	a.x.remember(room, "p1", "s", state("old")) // used again
	one := state("old").memory()
	if one < 8000 {
		t.Fatalf("a summary of 1000 positions counts as %d bytes", one)
	}
	a.x.mu.Lock()
	a.x.trimPushMemory(2 * (one + len("middle")))
	kept := len(a.x.known)
	a.x.trimPushMemory(one)
	a.x.mu.Unlock()
	if _, ok := a.x.knownHave(room, "p1", "s"); kept != 3 || !ok || len(a.x.known) != 1 {
		t.Fatalf("%d entries fit in two summaries, then %d are left, p1 among them %v; want 3, 1, true", kept, len(a.x.known), ok)
	}
}
