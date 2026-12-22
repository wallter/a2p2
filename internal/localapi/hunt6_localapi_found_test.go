package localapi

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestInboxSaysHowManyStreamsAreStillFetching(t *testing.T) {
	t.Parallel()

	seedA := append([]byte{1}, make([]byte, 31)...)
	seedB := append([]byte{2}, make([]byte, 31)...)
	a, b := newPairSeeds(t, seedA, seedB)
	keyB := core.DeriveKey(seedB)
	ctx := context.Background()

	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	q := call[RequestsResp](t, a.c, "requests", Empty{}).Requests[0]
	call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Text: q.Text, Approve: true})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})

	now := time.Now()
	put := func(r *core.Record, keepBody bool) string {
		t.Helper()
		if !keepBody {
			r = r.WithoutBody()
		}
		v, err := r.Verified(core.Keys(func(string) *core.PublicKey { return keyB.Public() }))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := a.st.PutRecord(ctx, v, store.PutOpts{Now: now, MayRead: true}); err != nil || out != store.OutcomeStored {
			t.Fatalf("put record: %s %v", out, err)
		}
		return v.ID()
	}
	newRec := func(f core.RecordFields) *core.Record {
		t.Helper()
		r, err := core.NewRecord(keyB, f)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	first := put(newRec(core.RecordFields{Room: room.ID, Epoch: "00000000000000f1", Seq: 1,
		Kind: core.KindMessage, Agent: "bob", Created: now, Text: "history"}), true)
	brief := newRec(core.RecordFields{Room: room.ID, Epoch: "00000000000000f1", Seq: 2,
		Prev: first, Kind: core.KindMessage, Agent: "bob", Created: now, Text: "brief",
		To: []core.Addressee{{Node: a.id, Agent: "w1"}}})
	header := put(brief, false)
	put(newRec(core.RecordFields{Room: room.ID, Epoch: "00000000000000f1", Seq: 3,
		Prev: header, Kind: core.KindMessage, Agent: "bob", Created: now, Text: "after"}), true)

	w1 := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "w1", Cwd: "/w/w1"}).ID

	v, err := a.s.Inbox(ctx, w1, "", node.InboxOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Waiting) != 1 || v.Waiting[0].Reason != node.WaitText || v.Waiting[0].At != header {
		t.Fatalf("surface waiting = %+v, want one wait at %s", v.Waiting, header)
	}

	in := call[InboxResp](t, a.c, "inbox", InboxReq{Agent: w1})
	if len(in.Waiting) != 1 {
		t.Fatalf("inbox waiting = %+v, want the one stream still fetching its text", in.Waiting)
	}
}
