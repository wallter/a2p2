package node

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func threeAdmins(t *testing.T) (a, b, c *lnode, room string) {
	t.Helper()
	clock := lclock()
	a, b, c = newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	a.change(room, Change{Kind: core.EntryAdmin, Target: c.id})
	b.pull(room, a)
	b.confirm(b.requests(room)[0].ID)
	a.pull(room, b)
	c.pin(room, b)
	c.pull(room, b)
	wantNodes(t, "admins", c.state(room).Admins, a.id, b.id, c.id)
	return a, b, c, room
}

var (
	fakeMu    sync.Mutex
	fakeNodes = map[int]string{}
)

func fakeNode(i int) string {
	fakeMu.Lock()
	defer fakeMu.Unlock()
	if id, ok := fakeNodes[i]; ok {
		return id
	}
	id := derive([]byte(fmt.Sprintf("fake node %d", i))).NodeID()
	fakeNodes[i] = id
	return id
}

func flood(t *testing.T, b *lnode, room string, from, n int) []string {
	t.Helper()
	var out []string
	for i := from; i < from+n; i++ {
		got := b.change(room, Change{Kind: core.EntryAdmin, Target: fakeNode(i), Name: "x"})
		if got.Effect != EffectPending || got.Reason != members.ReasonNeedsSecond {
			t.Fatalf("flood entry %d: %+v", i, got)
		}
		out = append(out, got.Entry)
	}
	return out
}

func raisedFor(t *testing.T, n *lnode, room, entry string) bool {
	t.Helper()
	qs, err := n.st.Requests(context.Background(), room, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range qs {
		if q.Seconds == entry {
			return true
		}
	}
	return false
}

func TestHostileAdminFloodingSecondRequestsCannotBlockItsRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, 40)
	a.pull(room, b)
	c.pull(room, b)
	if na, nc := len(a.requests(room)), len(c.requests(room)); na != soloLimit || nc != soloLimit {
		t.Fatalf("pending after the flood: a=%d c=%d, want %d each", na, nc, soloLimit)
	}

	a.tick()
	q, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id})
	if err != nil {
		t.Fatalf("propose remove(b) on flooded a: %v", err)
	}
	rm := a.confirm(q.ID)
	if rm.Effect != EffectPending || rm.Reason != members.ReasonNeedsSecond {
		t.Fatalf("remove(b) on a: %+v", rm)
	}

	c.pull(room, a)
	if !raisedFor(t, c, room, rm.Entry) {
		t.Fatal("remove(b) was not raised on c")
	}
	var second store.Request
	for _, q := range c.requests(room) {
		if q.Seconds == rm.Entry {
			second = q
		}
	}
	if second.Action != ActionRemove || second.Node != b.id {
		t.Fatalf("c's request: %+v", second)
	}
	c.confirm(second.ID)
	if st := c.state(room); slices.Contains(st.Admins, b.id) || slices.Contains(st.Members, b.id) {
		t.Fatalf("b still in the room on c: %+v", st)
	}
	a.pull(room, c)
	if st := a.state(room); slices.Contains(st.Members, b.id) {
		t.Fatal("b still a member on a")
	}
}

func TestAFloodersWaitingEntriesAreRaisedAFewAtATimeAsThePersonDecides(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, soloLimit+6)
	c.pull(room, b)
	first := c.requests(room)
	if len(first) != soloLimit {
		t.Fatalf("pending: %d", len(first))
	}
	seen := map[string]bool{}
	for _, q := range first {
		seen[q.Seconds] = true
	}
	if _, err := c.r.Confirm(ctx, first[0].ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	next := c.requests(room)
	if len(next) != soloLimit {
		t.Fatalf("pending after one decline: %d", len(next))
	}
	fresh := 0
	for _, q := range next {
		if !seen[q.Seconds] {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("entries newly raised after a decline: %d", fresh)
	}
	c.restart()
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("pending after a restart: %d", n)
	}
	all, err := c.st.Requests(ctx, room, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != soloLimit+1 {
		t.Fatalf("requests in all: %d", len(all))
	}
}

func TestAWaitingEntryLeftUnraisedIsRaisedAtStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, soloLimit+2)
	c.pull(room, b)
	qs := c.requests(room)
	if len(qs) != soloLimit {
		t.Fatalf("pending: %d", len(qs))
	}

	if err := c.st.DecideRequest(ctx, qs[0].ID, store.RequestDeclined, "", *c.clock); err != nil {
		t.Fatal(err)
	}
	if n := len(c.requests(room)); n != soloLimit-1 {
		t.Fatalf("pending after the store decline: %d", n)
	}
	c.restart()
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("pending after a restart: %d, want %d", n, soloLimit)
	}
}

const soloLimit = MaxRaisedRequests - MaxRaisedPerSigner

func TestAPendingRemovalOfAnAdminTakesNoPlaceFromOtherRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, c, room := threeAdmins(t)
	ids := flood(t, b, room, 0, MaxRaisedRequests)
	c.pull(room, b)

	for i, id := range ids {
		if len(c.requests(room)) >= MaxRaisedRequests-1 {
			break
		}
		if raisedFor(t, c, room, id) {
			continue
		}
		q := store.Request{ID: fmt.Sprintf("q_%032x", i+1), Kind: string(core.EntryAdmin), Room: room, Node: fakeNode(i),
			Name: "x", Seconds: id, Action: ActionAdmitAdmin, Role: RoleAdmin, Created: *c.clock, State: store.RequestPending}
		if err := c.st.CreateRequest(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(c.requests(room)); n != MaxRaisedRequests-1 {
		t.Fatalf("pending on c: %d", n)
	}
	b.tick()
	q, err := proposeAnyKnown(b.r, ctx, room, Change{Kind: core.EntryRemove, Target: a.id})
	if err != nil {
		t.Fatal(err)
	}
	rm := b.confirm(q.ID)
	c.pull(room, b)
	if _, ok := pendingFor(c, room, rm.Entry); !ok {
		t.Fatal("remove(a) not raised on c")
	}
	honest := flood(t, a, room, 100, 1)[0]
	c.pull(room, a)
	second, ok := pendingFor(c, room, honest)
	if !ok {
		t.Fatalf("a's entry not raised: b's pending removal took the last place (%d pending)", len(c.requests(room)))
	}
	c.confirm(second.ID)
	if !slices.Contains(c.state(room).Admins, fakeNode(100)) {
		t.Fatal("a's entry not seconded on c")
	}
}

func TestAnHonestAdminsFifthEntryIsRaisedWhenTheRoomHasSparePlaces(t *testing.T) {
	t.Parallel()
	_, b, c, room := threeAdmins(t)
	ids := flood(t, b, room, 0, MaxRaisedPerSigner+2)
	c.pull(room, b)
	for i, id := range ids {
		if _, ok := pendingFor(c, room, id); !ok {
			t.Fatalf("entry %d of %d not raised; pending: %d", i+1, len(ids), len(c.requests(room)))
		}
	}
	q, _ := pendingFor(c, room, ids[MaxRaisedPerSigner])
	if q.Action != ActionAdmitAdmin {
		t.Fatalf("c's request: %+v", q)
	}
	c.confirm(q.ID)
	if !slices.Contains(c.state(room).Admins, fakeNode(MaxRaisedPerSigner)) {
		t.Fatal("the fifth entry was not seconded on c")
	}
}

func TestUnderContentionEachAdminKeepsThePlacesOfItsOwnBudget(t *testing.T) {
	t.Parallel()
	a, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, 40)
	c.pull(room, b)
	if n := len(c.requests(room)); n != soloLimit {
		t.Fatalf("b's entries raised on c: %d, want %d", n, soloLimit)
	}
	ids := flood(t, a, room, 100, MaxRaisedPerSigner+1)
	c.pull(room, a)
	for i, id := range ids {
		if _, ok := pendingFor(c, room, id); ok != (i < MaxRaisedPerSigner) {
			t.Fatalf("a's entry %d raised: %v", i+1, ok)
		}
	}
	if n := len(c.requests(room)); n != MaxRaisedRequests {
		t.Fatalf("pending on c: %d", n)
	}
}

func TestSecondingRequestsDoNotFillTheSendWithFilesBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, c, room := threeAdmins(t)
	flood(t, b, room, 0, 4)
	c.pull(room, b)
	for i := 0; i < MaxPendingRequests; i++ {
		q := store.Request{ID: fmt.Sprintf("q_%032x", i+1), Kind: store.RequestSendFiles, Room: room,
			Created: *c.clock, State: store.RequestPending, Draft: "{}", Terms: "t"}
		if err := c.st.CreateSendRequest(ctx, q, nil, MaxPendingRequests); err != nil {
			t.Fatalf("send request %d with %d seconding requests waiting: %v", i, MaxRaisedPerSigner, err)
		}
	}
	q := store.Request{ID: fmt.Sprintf("q_%032x", 999), Kind: store.RequestSendFiles, Room: room,
		Created: *c.clock, State: store.RequestPending, Draft: "{}", Terms: "t"}
	if err := c.st.CreateSendRequest(ctx, q, nil, MaxPendingRequests); err == nil {
		t.Fatal("the own budget is not capped")
	}
}
