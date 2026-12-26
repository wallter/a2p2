package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestJoinPagesInArrivalOrderAcrossAConcurrentEntryAndACrash(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	ws := signChain(t, a, room, 300)
	if _, err := a.r.Receive(ctx, room, 0, ws...); err != nil {
		t.Fatal(err)
	}
	tok := a.invite(room, RoleMember, false)
	cctx, cancel := context.WithCancel(ctx)
	var once sync.Once
	j := b.hookedJoiner(jn, hookLink{after: func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error) {
		if q.Op == wire.JoinPoll && q.After == 0 && rp.Status == http.StatusOK {
			once.Do(func() {

				a.change(room, Change{Kind: core.EntryAdd, Target: fakeNode(999), Name: "late"})
				cancel()
			})
		}
		return rp, nil
	}})
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	if _, err := j.Resume(cctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("resume: %v", err)
	}
	b.restart()
	wantOutcome(t, b.resume(b.joiner(jn), time.Minute), wire.JoinStateSigned, "")
	wa, _ := a.r.Offer(room)
	wb, _ := b.r.Offer(room)
	ids := func(ws [][]byte) []string {
		var out []string
		for _, w := range ws {
			e, err := core.ParseEntry(w)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, e.ID())
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(ids(wa), ids(wb)) || len(wa) != 303 {
		t.Fatalf("entries: a %d, b %d", len(wa), len(wb))
	}
	sameState(t, "a and b", a.state(room), b.state(room))
}

func heldWires(t *testing.T, a *lnode, room string, from, n int) [][]byte {
	t.Helper()
	var out [][]byte
	for i := from; i < from+n; i++ {
		missing := fmt.Sprintf("%064x", i+1)
		e, err := core.NewEntry(a.key, core.EntryFields{Room: room, Seq: int64(5000 + i), Prev: missing,
			Parents: []string{missing}, Kind: core.EntryAdd, Target: fakeNode(7000 + i), TargetKey: testKeys(fakeNode(7000 + i)), Name: "h", Created: *a.clock})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Wire())
	}
	return out
}

func TestJoinPagingContinuesAcrossAnEvictedHeldRow(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	receive := func(ws [][]byte) {
		for len(ws) > 0 {
			k := min(len(ws), 200)
			if _, err := a.r.Receive(ctx, room, 0, ws[:k]...); err != nil {
				t.Fatal(err)
			}
			ws = ws[k:]
		}
	}
	receive(heldWires(t, a, room, 0, 1))
	receive(signChain(t, a, room, 300))
	tok := a.invite(room, RoleMember, false)
	var nexts, afters []int64
	var once sync.Once
	j := b.hookedJoiner(jn, hookLink{after: func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error) {
		if q.Op == wire.JoinPoll && rp.Status == http.StatusOK {
			afters = append(afters, q.After)
			var a2 wire.JoinAnswer
			_ = jsonDecode(rp.Body, &a2)
			nexts = append(nexts, a2.Next)
			once.Do(func() { receive(heldWires(t, a, room, 1, 1024)) })
		}
		return rp, nil
	}})
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	os := b.resume(j, time.Minute)
	if len(os) != 1 || os[0].State != wire.JoinStateSigned {
		t.Fatalf("outcome: %+v", os)
	}
	if _, held := a.r.rooms[room].state[mustID(t, heldWires(t, a, room, 0, 1)[0])]; held {
		t.Fatal("the oldest held row was not evicted")
	}
	for i := 1; i < len(afters); i++ {
		if afters[i] != nexts[i-1] {
			t.Fatalf("after %v, next %v", afters, nexts)
		}
	}
	sameState(t, "a and b", a.state(room), b.state(room))
	if !slices.Equal(acceptedHeads(a.r.rooms[room]), acceptedHeads(b.r.rooms[room])) {
		t.Fatal("heads differ")
	}
}

func mustID(t *testing.T, w []byte) string {
	t.Helper()
	e, err := core.ParseEntry(w)
	if err != nil {
		t.Fatal(err)
	}
	return e.ID()
}
