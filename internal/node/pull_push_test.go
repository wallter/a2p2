package node

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

// answers records what the memory network gives to node, by the form of each answer.
type answers struct {
	pushed  [][]string // the record ids of each push
	digests int        // answers that only say what differs
	other   int
}

func watchAnswers(net *memNet, node string) *answers {
	got := &answers{}
	net.tamper = func(from, _ string, r *wire.PullResponse) {
		switch {
		case from != node:
		case r.Pushed():
			got.pushed = append(got.pushed, pageIDs(r.Page))
		case r.Digests != nil:
			got.digests++
		default:
			got.other++
		}
	}
	return got
}

func pageIDs(page []json.RawMessage) (ids []string) {
	for _, w := range page {
		if r, err := core.ParseRecord(w); err == nil {
			ids = append(ids, r.ID())
		}
	}
	return ids
}

// waitedPull has b wait at a while do runs, and gives what became of the whole pull.
func waitedPull(t *testing.T, a, b *pnode, room string, do func()) (PullStats, error) {
	t.Helper()
	a.x.after = func(time.Duration) <-chan time.Time { return nil }
	held := a.x.NextHold(room, b.id)
	type result struct {
		st  PullStats
		err error
	}
	done := make(chan result, 1)
	go func() {
		st, err := b.x.Pull(context.Background(), room, a.id, PullOpts{WaitMS: 60000})
		done <- result{st, err}
	}()
	select {
	case <-held:
	case r := <-done:
		t.Fatalf("answered without a wait: %+v", r)
	case <-time.After(10 * time.Second):
		t.Fatal("never waited")
	}
	do()
	select {
	case r := <-done:
		return r.st, r.err
	case <-time.After(10 * time.Second):
		t.Fatal("the wait never ended")
		return PullStats{}, nil
	}
}

func TestAWaitingPullIsAnsweredWithTheNewRecordInOneRequest(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	var id string
	st, err := waitedPull(t, a, b, room, func() {
		*a.clock = a.clock.Add(30 * time.Second)
		id = a.send(room, "alice", "hello")
	})
	if err != nil || st.Requests != 1 || st.Stored != 1 || !st.Closed || got.digests+got.other != 0 {
		t.Fatalf("%+v %v, answers %+v; want one request that brings the record and closes", st, err, got)
	}
	if h, ok := b.held(room, id); !ok || h.Reason != store.ReasonLive {
		t.Fatalf("b holds %+v %v", h, ok)
	}
	if err := b.st.View(context.Background(), func(rd *store.Reader) error {
		heard, err := rd.LastHeard(a.id)
		if !heard[a.id].Equal(*b.clock) {
			t.Errorf("b heard from a at %v, want the time of the push %v", heard[a.id], *b.clock)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if st := b.mustPull(room, a, PullOpts{}); st.Requests != 1 || st.Same != 1 {
		t.Fatalf("the next pull: %+v, want one answer that nothing differs", st)
	}
}

func TestMessagesThatFollowEachOtherAreAllPushedAndTheSenderLearnsOfTheCopies(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	if _, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "1") }); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		a.send(room, "alice", "written while b was on its way back")
		if st := b.mustPull(room, a, PullOpts{WaitMS: 60000}); st.Requests != 1 || st.Stored != 1 || !st.Closed {
			t.Fatalf("message %d: %+v, want it in one request", i+2, st)
		}
		if c := reportedCopy(t, a, b.id, room); c != int64(i+1) {
			t.Fatalf("after message %d a knows of %d copies at b, want %d", i+2, c, i+1)
		}
	}
	if len(got.pushed) != 4 || got.digests != 0 {
		t.Fatalf("answers %+v, want four pushes", got)
	}
}

func TestAPushedRecordIsNotOfferedBackThoughThePeerAskedDuringTheWait(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	if _, err := waitedPull(t, a, b, room, func() {
		a.mustPull(room, b, PullOpts{}) // b learns what a holds before the push
		a.send(room, "alice", "hello")
	}); err != nil {
		t.Fatal(err)
	}
	if st := b.mustPull(room, a, PullOpts{Offer: true}); st.Offered != 0 {
		t.Fatalf("b offers what a pushed: %+v", st)
	}
}

func TestAPushThatIsCheckedLateDoesNotHideWhatItsSenderSaidSince(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	var once sync.Once
	var told int64
	b.m.testHook = func(point string) error {
		if point == "pull:check" {
			once.Do(func() { // the push has arrived; a writes more and tells b before b applies it
				a.send(room, "alice", "two")
				a.mustPull(room, b, PullOpts{})
				told = seenAt(t, b, a.id, a.id, room)
			})
		}
		return nil
	}
	if _, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "one") }); err != nil {
		t.Fatal(err)
	}
	if got, want := seenAt(t, b, a.id, a.id, room), told; got != want || want == 0 {
		t.Fatalf("b believes that a holds %d of its own records, but a said %d last", got, want)
	}
}

func reportedCopy(t *testing.T, n *pnode, peer, room string) int64 {
	t.Helper()
	return seenAt(t, n, peer, n.id, room)
}

// seenAt is how many records of an author n believes the peer to hold.
func seenAt(t *testing.T, n *pnode, peer, author, room string) (c int64) {
	t.Helper()
	err := n.m.view(context.Background(), room, func(v *roomView) error {
		obs, err := v.rd.Observed(room, peer)
		m, _ := observedMap(obs)
		for _, s := range m[author].Detail {
			c += s.C
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestARecordThatThePeerRefusesIsPushedOnce(t *testing.T) {
	t.Parallel()
	net := newMemNet()
	a, b := newPNode(t, net, "a", newLNode(t, "a", lclock())), newPNode(t, net, "b", newLNode(t, "b", lclock()))
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, a.lnode)
	b.pull(room, a.lnode)
	a.register("alice")
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	*a.clock = a.clock.Add(48 * time.Hour)
	var early string
	if st, err := waitedPull(t, a, b, room, func() { early = a.send(room, "alice", "dated ahead") }); err != nil || st.Stored != 0 {
		t.Fatalf("%+v %v, want the record refused", st, err)
	}
	for range 3 {
		a.send(room, "alice", "later")
		b.mustPull(room, a, PullOpts{WaitMS: 60000})
	}
	n := 0
	for _, ids := range got.pushed {
		for _, id := range ids {
			if id == early {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("the refused record was pushed %d times, want once", n)
	}
	*b.clock = b.clock.Add(48 * time.Hour)
	if st := b.mustPull(room, a, PullOpts{}); st.Stored != 4 {
		t.Fatalf("once its clock agrees: %+v, want all 4 stored", st)
	}
}

func TestAPushThatIsLostCutOrSpoiledIsMadeGoodByAnOrdinaryRound(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(*wire.PullResponse){
		"cut":      func(r *wire.PullResponse) { r.Page = r.Page[:1] },
		"no first": func(r *wire.PullResponse) { r.Page = r.Page[1:] },
		"repeated": func(r *wire.PullResponse) { r.Page = append(r.Page, r.Page...) },
		"wrong sum": func(r *wire.PullResponse) {
			r.Sum = wire.Sum(map[string]string{r.Sum: r.Sum})
		},
		"lost": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b, net, room := pairWithHistory(t)
			b.mustPull(room, a, PullOpts{})
			if _, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "1") }); err != nil {
				t.Fatal(err)
			}
			hit := false
			if spoil == nil {
				net.lose = func(_, _ string, _ *wire.PullRequest, r *wire.PullResponse) bool {
					first := r.Pushed() && !hit
					hit = hit || first
					return first
				}
			} else {
				net.tamper = func(_, _ string, r *wire.PullResponse) {
					if r.Pushed() && !hit {
						hit = true
						spoil(r)
					}
				}
			}
			a.send(room, "alice", "2")
			a.send(room, "alice", "3")
			st, err := b.pullFrom(room, a, PullOpts{WaitMS: 60000})
			if spoil == nil {
				if err == nil {
					t.Fatal("the lost answer was no error")
				}
				st, err = b.pullFrom(room, a, PullOpts{WaitMS: 60000})
			}
			if err != nil || !hit || len(b.records(room)) != 3 {
				t.Fatalf("spoiled %v, %+v %v: b holds %d records, want 3", hit, st, err, len(b.records(room)))
			}
		})
	}
}

func TestAMachineRemovedWhileItWaitsIsPushedNothing(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	a.x.atRelease = func(r, _ string, _ *wire.PullRequest) {
		a.x.atRelease = nil
		a.change(r, Change{Kind: core.EntryRemove, Target: b.id})
	}
	_, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "x") })
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Code != wire.CodeNotMember || len(got.pushed)+got.digests+got.other != 0 {
		t.Fatalf("%v, answers %+v; want a refusal and nothing else", err, got)
	}
}

func TestAChangeOfTheRoomWhileAPullWaitsIsAnsweredWithoutAPush(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	c := newLNode(t, "c", a.clock)
	a.x.atRelease = func(r, _ string, _ *wire.PullRequest) {
		a.x.atRelease = nil
		a.change(r, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee"})
	}
	st, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "x") })
	if err != nil || len(got.pushed) != 0 || got.digests == 0 || st.Entries == 0 || len(b.records(room)) != 1 {
		t.Fatalf("%+v %v, answers %+v, %d records; want the change by the ordinary answer", st, err, got, len(b.records(room)))
	}
}

func TestAPushGivesAMachineWithoutHistoryNoEarlierText(t *testing.T) {
	t.Parallel()
	a, _, net, room := pairWithHistory(t)
	old := a.send(room, "alice", "before")
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee"})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	for range 3 { // the two sums differ for good, so c waits with what it last saw
		c.mustPull(room, a, PullOpts{})
	}
	got := watchAnswers(net, c.id)
	var id string
	if _, err := waitedPull(t, a, c, room, func() { id = a.send(room, "alice", "after") }); err != nil {
		t.Fatal(err)
	}
	if h, ok := c.held(room, id); !ok || h.Reason != store.ReasonLive {
		t.Fatalf("c holds the new message as %+v %v", h, ok)
	}
	if h, ok := c.held(room, old); !ok || h.Reason == store.ReasonLive {
		t.Fatalf("c holds the earlier message as %+v %v, want its header only", h, ok)
	}
	if len(got.pushed) != 1 || len(got.pushed[0]) != 1 || got.pushed[0][0] != id {
		t.Fatalf("answers %+v, want one push with the new message", got)
	}
}

// Until v0.20.0 a machine neither asks for a push nor knows the field; both are the same exchange as before.
func TestWithoutPushInTheRequestAWaitIsAnsweredWithDigests(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	got := watchAnswers(net, b.id)
	net.tamperReq = func(_, _ string, q *wire.PullRequest) { q.Push = false }
	st, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "x") })
	if err != nil || len(got.pushed) != 0 || st.Requests != 3 || st.Stored != 1 {
		t.Fatalf("%+v %v, answers %+v; want the three requests of before", st, err, got)
	}
}

func TestAPushThatWasNotAskedForOrHasAnotherFormIsRefused(t *testing.T) {
	t.Parallel()
	a, b, net, room := pairWithHistory(t)
	b.mustPull(room, a, PullOpts{})
	var r *wire.PullResponse
	net.tamper = func(_, _ string, resp *wire.PullResponse) { r = resp }
	if _, err := waitedPull(t, a, b, room, func() { a.send(room, "alice", "x") }); err != nil {
		t.Fatal(err)
	}
	q := &wire.PullRequest{Sum: r.Sum, WaitMS: 1000, Push: true}
	if err := checkResponse(r, q, wire.MaxResponseBytes); err != nil || !r.Pushed() {
		t.Fatalf("the push itself: %v", err)
	}
	if checkResponse(r, &wire.PullRequest{Sum: r.Sum, WaitMS: 1000}, wire.MaxResponseBytes) == nil {
		t.Error("a push that was not asked for was taken")
	}
	for name, change := range map[string]func(*wire.PullResponse){
		"more":        func(r *wire.PullResponse) { r.More = true },
		"same":        func(r *wire.PullResponse) { r.Same = true },
		"digests":     func(r *wire.PullResponse) { r.Digests = map[string]string{a.id: r.Sum} },
		"detail":      func(r *wire.PullResponse) { r.Detail = map[string][]wire.StreamDetail{} },
		"log entries": func(r *wire.PullResponse) { r.Log.Entries = []json.RawMessage{[]byte("{}")} },
		"no sum":      func(r *wire.PullResponse) { r.Sum = "" },
		"bad sum":     func(r *wire.PullResponse) { r.Sum = "xyz" },
		"authors":     func(r *wire.PullResponse) { r.Authors = []string{a.id} },
	} {
		c := *r
		change(&c)
		if checkResponse(&c, q, wire.MaxResponseBytes) == nil {
			t.Errorf("a push with %s was taken", name)
		}
	}
}
