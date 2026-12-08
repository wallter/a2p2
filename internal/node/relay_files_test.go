package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// TestARelaysFileSendIsMarkedOnlyIfReservedWhenPublished (D95): a send
// with files is published when the person approves it, and the mark is
// decided in that transaction: marked when the reservation still holds,
// unmarked when it was removed between staging and approval.
func TestARelaysFileSendIsMarkedOnlyIfReservedWhenPublished(t *testing.T) {
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	st := a.m.st
	if _, _, err := st.AddRelay(ctx, "slack", RelayHarness, *a.clock); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TouchAgent(ctx, store.Agent{ID: "slack@" + short(a.id), Label: "slack", Harness: RelayHarness}, *a.clock); err != nil {
		t.Fatal(err)
	}
	if _, err := a.m.Register(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	send := func(name string) FileSendResult {
		t.Helper()
		res, err := a.f.RequestSend(ctx, FileSend{Draft: Draft{Room: room, Agent: "slack", Text: "the report"},
			Files: []string{writeSource(t, name, "bytes of "+name)}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	approve := func(res FileSendResult) store.RoomRecord {
		t.Helper()
		c, err := a.f.ApproveSend(ctx, res.Request, res.Terms)
		if err != nil || c.State != store.RequestApproved || c.Entry == "" {
			t.Fatalf("approve: %+v %v", c, err)
		}
		return store.RoomRecord{Room: room, Record: c.Entry}
	}
	marked := approve(send("a.txt"))
	staged := send("b.txt")
	a.tick()
	if _, err := st.RemoveRelay(ctx, "slack"); err != nil {
		t.Fatal(err)
	}
	unmarked := approve(staged)
	m, err := st.RelayMarks(ctx, []store.RoomRecord{marked, unmarked})
	if err != nil || m[marked] != "slack" || m[unmarked] != "" {
		t.Fatalf("marks %v %v (marked %s, unmarked %s)", m, err, marked.Record, unmarked.Record)
	}
	_ = b
}
