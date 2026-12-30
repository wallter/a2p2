package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

func pairKnownComputers(t *testing.T, a, b *allowSide) (AllowanceView, AllowanceView) {
	t.Helper()
	ctx := context.Background()
	if a.s.book == nil {
		a.s.book = addrbook.NewBook()
	}
	if b.s.book == nil {
		b.s.book = addrbook.NewBook()
	}
	a.s.book.Learn(b.id, []string{addrOf(b.lnode)}, time.Now())
	b.s.book.Learn(a.id, []string{addrOf(a.lnode)}, time.Now())
	shown, err := a.s.OfferPair(ctx, b.id)
	if err != nil {
		t.Fatalf("offer pairing from %s to %s: %v", a.name, b.name, err)
	}
	pa, err := a.s.GivePair(ctx, b.id, shown)
	if err != nil {
		t.Fatalf("pair %s with %s: %v", a.name, b.name, err)
	}
	shown, err = b.s.OfferPair(ctx, a.id)
	if err != nil {
		t.Fatalf("offer pairing from %s to %s: %v", b.name, a.name, err)
	}
	pb, err := b.s.GivePair(ctx, a.id, shown)
	if err != nil {
		t.Fatalf("pair %s with %s: %v", b.name, a.name, err)
	}
	return pa, pb
}

func computersAlreadySharingRoom(t *testing.T) (clock *time.Time, jn *joinNet, a, b *allowSide, room string) {
	t.Helper()
	clock, jn, a, b, room = allowPair(t)
	ready(t, a, b, room)
	if out, err := b.allowedJoin(a.allowedInvite(room)); err != nil || out.State != wire.JoinStateSigned {
		t.Fatalf("initial shared room: %+v %v", out, err)
	}
	return clock, jn, a, b, room
}

func addOrdinaryMember(t *testing.T, admin *allowSide, other *allowSide, room string) {
	t.Helper()
	tok := admin.invite(room, RoleMember, false)
	j := other.joiner(admin.jn)
	other.preview(j, tok)
	if out := other.accept(j, tok, 0); out.State != wire.JoinStateAccepted {
		t.Fatalf("%s accepted the room invite: %+v", other.name, out)
	}
	admin.confirm(admin.onlyRequest(room).ID)
	wantOutcome(t, other.resume(j, time.Minute), wire.JoinStateSigned, "")
}

func acceptSharedRoom(t *testing.T, admin, joiner *allowSide, room string) JoinOutcome {
	t.Helper()
	ref, err := admin.s.ShareRoom(context.Background(), "alice", room, joiner.id)
	if err != nil {
		t.Fatalf("share %s with %s: %v", room, joiner.name, err)
	}
	if len(ref) != 41 || ref[8] != '.' || !strings.HasPrefix(ref, short(admin.id)+".") {
		t.Fatalf("room share reference %q is not compact and bound to its admin", ref)
	}
	out, err := joiner.s.AcceptRoom(context.Background(), "bob", ref, time.Minute)
	if err != nil {
		t.Fatalf("accept %s from %s: %v", room, admin.name, err)
	}
	if out.State != wire.JoinStateSigned || out.Room != room || out.Role != RoleMember || !out.History {
		t.Fatalf("accepted room: %+v, want signed member with history", out)
	}
	return out
}

func TestPairedComputersCanShareRepeatedRoomsWithMemberHistory(t *testing.T) {
	t.Parallel()
	_, _, a, b, _ := computersAlreadySharingRoom(t)
	pa, pb := pairKnownComputers(t, a, b)
	ctx := context.Background()
	pullNet := newMemNet()
	aPull := newPNode(t, pullNet, a.name, a.lnode)
	bPull := newPNode(t, pullNet, b.name, b.lnode)

	newRoom := a.create("fresh")
	acceptSharedRoom(t, a, b, newRoom)
	wantNodes(t, "new shared room members", b.state(newRoom).Members, a.id, b.id)

	existing := a.create("existing")
	a.register("alice")
	before := a.send(existing, "alice", "message from before the share")
	acceptSharedRoom(t, a, b, existing)
	wantNodes(t, "existing shared room members", b.state(existing).Members, a.id, b.id)
	bPull.mustPull(existing, aPull, PullOpts{})
	found := false
	var got []string
	for _, record := range b.records(existing) {
		got = append(got, record.ID())
		found = found || record.ID() == before
	}
	if !found {
		t.Fatalf("the member did not receive the room history that was shared: before=%s got=%v", before, got)
	}
	third := a.create("third")
	acceptSharedRoom(t, a, b, third)

	for _, side := range []struct {
		node *allowSide
		id   string
	}{{a, pa.ID}, {b, pb.ID}} {
		all, err := side.node.s.Allowances(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stillOpen := false
		for _, got := range all {
			if got.ID == side.id && got.Open() {
				stillOpen = true
			}
		}
		if !stillOpen {
			t.Fatalf("pairing %s ended after repeated room sharing", side.id)
		}
	}

	if _, err := a.s.StopAllow(ctx, pa.ID); err != nil {
		t.Fatal(err)
	}
	afterStop := a.create("after-stop")
	if _, err := a.s.ShareRoom(ctx, "alice", afterStop, b.id); err == nil {
		t.Fatal("sharing continued after the local pairing was stopped")
	}
}

func TestRoomSharingRequiresBothPairingsAndBindsTheShownComputer(t *testing.T) {
	t.Parallel()
	clock, jn, a, b, shared := computersAlreadySharingRoom(t)
	ctx := context.Background()

	shown, err := a.s.OfferPair(ctx, b.id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.s.GivePair(ctx, b.id, shown)
	if err != nil {
		t.Fatal(err)
	}
	room := a.create("private")
	ref, err := a.s.ShareRoom(ctx, "alice", room, b.id)
	if err != nil {
		t.Fatalf("share under one-sided pair: %v", err)
	}
	dials := b.dials
	if _, err := b.s.AcceptRoom(ctx, "bob", ref, time.Minute); err == nil {
		t.Fatal("an unpaired computer accepted a room")
	}
	if b.dials != dials {
		t.Fatalf("unpaired accept dialled: %d to %d", dials, b.dials)
	}

	// The confirmation text is bound to the full key selected from the room.
	c := newAllowSide(t, "c", clock, jn)
	addOrdinaryMember(t, a, c, shared)
	if _, err := a.s.GivePair(ctx, c.id, shown); err == nil {
		t.Fatal("the confirmation for b paired a different computer")
	}
	if _, err := c.s.SetNetwork(ctx, Network{State: NetworkOutbound}); err != nil {
		t.Fatal(err)
	}
	c.surface()
	_, _ = pairKnownComputers(t, a, c)

	dials = c.dials
	if out, err := c.s.AcceptRoom(ctx, "carol", ref, time.Minute); err == nil && out.State == wire.JoinStateSigned {
		t.Fatalf("a different paired computer accepted b's reference: %+v", out)
	}
	if c.dials == dials {
		t.Fatal("the paired wrong-key case did not reach the bound invite")
	}
	if _, err := a.s.ShareRoom(ctx, "alice", LocalLabel, b.id); err == nil {
		t.Fatal("the local-only room was shared")
	}
	shownB, err := b.s.OfferPair(ctx, a.id)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := b.s.GivePair(ctx, a.id, shownB)
	if err != nil {
		t.Fatalf("the other computer can pair independently: %v", err)
	}
	ref, err = a.s.ShareRoom(ctx, "alice", room, b.id)
	if err != nil {
		t.Fatalf("share before stopping b's pairing: %v", err)
	}
	if _, err := b.s.StopAllow(ctx, pb.ID); err != nil {
		t.Fatal(err)
	}
	dials = b.dials
	if _, err := b.s.AcceptRoom(ctx, "bob", ref, time.Minute); err == nil {
		t.Fatal("accept continued after the local pairing was stopped")
	}
	if b.dials != dials {
		t.Fatalf("stopped pairing dialled: %d to %d", dials, b.dials)
	}
}
