package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func pendingFor(n *lnode, room, entry string) (store.Request, bool) {
	for _, q := range n.requests(room) {
		if q.Seconds == entry {
			return q, true
		}
	}
	return store.Request{}, false
}

func TestARemovalOfAnAdminIsRaisedPastAFullPerSignerBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c, room := threeAdmins(t)
	flood(t, a, room, 0, soloLimit+1)
	c.pull(room, a)
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("a's entries raised on c: %d", n)
	}
	a.tick()
	q, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id})
	if err != nil {
		t.Fatal(err)
	}
	rm := a.confirm(q.ID)
	if rm.Effect != EffectPending {
		t.Fatalf("remove(b) on a: %+v", rm)
	}
	c.pull(room, a)
	second, ok := pendingFor(c, room, rm.Entry)
	if !ok || second.Action != ActionRemove || second.Node != b.id {
		t.Fatalf("remove(b) not raised on c past a's full budget: %+v", c.requests(room))
	}
	c.confirm(second.ID)
	if slices.Contains(c.state(room).Members, b.id) {
		t.Fatal("b still a member on c")
	}
}

func TestTheRoomWideSecondingBudgetHoldsAndARemovalPassesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c, room := threeAdmins(t)
	ids := flood(t, b, room, 0, MaxRaisedRequests+4)
	c.pull(room, b)

	for i, id := range ids {
		if raisedFor(t, c, room, id) {
			continue
		}
		if len(c.requests(room)) >= MaxRaisedRequests {
			break
		}
		q := store.Request{ID: fmt.Sprintf("q_%032x", i+1), Kind: string(core.EntryAdmin), Room: room, Node: fakeNode(i),
			Name: "x", Seconds: id, Action: ActionAdmitAdmin, Role: RoleAdmin, Created: *c.clock, State: store.RequestPending}
		if err := c.st.CreateRequest(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(c.requests(room)); n != MaxRaisedRequests {
		t.Fatalf("pending on c: %d", n)
	}
	honest := flood(t, a, room, 100, 1)[0]
	c.pull(room, a)
	if raisedFor(t, c, room, honest) {
		t.Fatal("an ordinary entry was raised past the room-wide budget")
	}
	a.tick()
	q, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id})
	if err != nil {
		t.Fatal(err)
	}
	rm := a.confirm(q.ID)
	c.pull(room, a)
	if _, ok := pendingFor(c, room, rm.Entry); !ok {
		t.Fatal("remove(b) not raised past the room-wide budget")
	}
}

func TestASecondingRequestWhoseEntryNoLongerWaitsIsClosed(t *testing.T) {
	t.Parallel()
	a, b, c, room := threeAdmins(t)
	ids := flood(t, b, room, 0, soloLimit+2)
	c.pull(room, b)
	a.pull(room, b)
	q, ok := pendingFor(a, room, ids[0])
	if !ok {
		t.Fatalf("a has no request for b's first entry: %+v", a.requests(room))
	}
	a.confirm(q.ID)
	c.pull(room, a)
	if _, ok := pendingFor(c, room, ids[0]); ok {
		t.Fatal("c's request for an entry already seconded is still pending")
	}
	if n := len(c.requests(room)); n != soloLimit-1 {
		t.Fatalf("pending on c: %d, want %d", n, soloLimit-1)
	}
	if _, ok := pendingFor(c, room, ids[soloLimit]); ok {
		t.Fatal("b's next entry took the place the new admin's budget keeps")
	}
	all, err := c.st.Requests(context.Background(), room, store.RequestFailed)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Seconds != ids[0] || all[0].Reason != ReasonNotWaiting {
		t.Fatalf("failed on c: %+v", all)
	}
}

func TestEntriesOfOneBatchAreRaisedInArrivalOrder(t *testing.T) {
	t.Parallel()
	_, b, c, room := threeAdmins(t)
	ids := flood(t, b, room, 0, soloLimit+8)
	c.pull(room, b)
	for i, id := range ids {
		if _, ok := pendingFor(c, room, id); ok != (i < soloLimit) {
			t.Fatalf("entry %d of the batch raised: %v; pending: %d", i, ok, len(c.requests(room)))
		}
	}
}

func TestAFailedRaiseIsRetriedAtTheNextPull(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, soloLimit+3)
	c.pull(room, b)
	fail := func(p string) error {
		if p == "ingest:requests" {
			return errors.New("injected")
		}
		return nil
	}
	c.m.testHook = fail
	t.Cleanup(func() { c.m.testHook = nil })
	if _, err := c.r.Confirm(ctx, c.requests(room)[0].ID, false, ConfirmOpts{}); err != nil {
		t.Fatalf("the decline reports the raise's failure: %v", err)
	}
	c.m.testHook = nil
	if n := len(c.requests(room)); n != soloLimit-1 {
		t.Fatalf("pending after the failed raise: %d", n)
	}
	c.pull(room, b)
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("pending after the next pull: %d", n)
	}

	if err := c.st.DecideRequest(ctx, c.requests(room)[0].ID, store.RequestDeclined, "", *c.clock); err != nil {
		t.Fatal(err)
	}
	c.m.testHook = fail
	c.restart()
	c.m.testHook = nil
	if _, err := c.r.State(room); err != nil {
		t.Fatalf("room after a start whose raise failed: %v", err)
	}
	c.pull(room, b)
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("pending after a start and a pull: %d", n)
	}
}

func TestTheOwnBudgetIsCheckedOnInsertAndARemovalOfAnAdminPassesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, _, room := threeAdmins(t)
	for i := 0; i < MaxPendingRequests; i++ {
		q := store.Request{ID: fmt.Sprintf("q_%032x", i+1), Kind: store.RequestSendFiles, Room: room,
			Created: *a.clock, State: store.RequestPending, Draft: "{}", Terms: "t"}
		if err := a.st.CreateSendRequest(ctx, q, nil, MaxPendingRequests); err != nil {
			t.Fatal(err)
		}
	}
	late := store.Request{ID: fmt.Sprintf("q_%032x", 999), Kind: string(core.EntryAdd), Room: room, Node: fakeNode(1),
		Name: "x", Action: ActionAdmit, Created: *a.clock, State: store.RequestPending, Cap: MaxPendingRequests}
	if err := a.st.CreateRequest(ctx, late); !errors.Is(err, store.ErrTooManyPending) {
		t.Fatalf("insert past the own budget: %v", err)
	}
	if _, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryAdd, Target: fakeNode(2), Name: "x"}); err == nil {
		t.Fatal("an add was proposed past the own budget")
	}
	if _, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id}); err != nil {
		t.Fatalf("removal of an admin with the own budget full: %v", err)
	}
	if _, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id}); err == nil {
		t.Fatal("a second removal of the same admin passed the own budget")
	}
}
