package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Two machines with networking off are connected by what agents do after
// the two permissions, with no call a person makes: the room side listens
// on the address shown, the joining side on none, the invite of a room of
// one is for a member, and exactly one entry, an add, is signed.
//
// Requirements: P3
func TestAllowSetupConnectsTwoMachinesWithNobodyPresent(t *testing.T) {
	_, _, a, b, room := allowPair(t)
	pa, pb := ready(t, a, b, room)
	if n, _ := LoadNetwork(context.Background(), a.st); n.State != NetworkOn || n.Listen != "0.0.0.0:7423" || n.IPv4Only {
		t.Fatalf("a's networking: %+v", n)
	}
	if n, _ := LoadNetwork(context.Background(), b.st); n.State != NetworkOutbound || n.Listen != "" {
		t.Fatalf("b's networking: %+v", n)
	}
	o, err := b.allowedJoin(a.allowedInvite("gpu"))
	if err != nil || o.State != JoinStateSigned || o.Role != RoleMember || o.History {
		t.Fatalf("join: %+v %v", o, err)
	}
	wantNodes(t, "members", a.state(room).Members, a.id, b.id)
	wantNodes(t, "admins", a.state(room).Admins, a.id)
	if a.r.signs != 1 || len(a.r.rooms[room].ents) != 2 {
		t.Fatalf("%d signed, %d entries: want one add beside the create", a.r.signs, len(a.r.rooms[room].ents))
	}
	wantUsed(t, a, pa.ID, 1, store.EndedUsed)
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	q, err := a.st.Requests(context.Background(), room, store.RequestApproved)
	if err != nil || len(q) != 1 || q[0].Allowance != pa.ID || q[0].AllowedBy != "claude-a2p2" || q[0].NotCaughtUp {
		t.Fatalf("the stored decision: %+v %v", q, err)
	}
	for side, want := range map[*allowSide][]string{
		a: {"let in computer", b.id, "by your permission of ", "used by claude-a2p2", "listens on 0.0.0.0:7423", "invites made: 1"},
		b: {"joined room " + room + " of computer", a.id, "used by codex-b", "outbound only"}} {
		id := pa.ID
		if side == b {
			id = pb.ID
		}
		for _, w := range want {
			if got := side.text(id); !strings.Contains(got, w) {
				t.Errorf("%s's record lacks %q:\n%s", side.name, w, got)
			}
		}
	}
}

// Test 1 of the review: a stranger opens a valid invite first. It is
// refused as with a wrong secret, the invite stays unbound and the place
// free, the refusal is recorded with its id, and the named machine joins.
func TestAllowStrangerOpeningTheInviteFirstCannotUseItUp(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	pa, _ := ready(t, a, b, room)
	tok := a.allowedInvite(room)
	c := newLNode(t, "c", clock)
	if _, err := c.joiner(jn).JoinPreview(context.Background(), tok, false); !isRefused(err, CodeBadSecret) {
		t.Fatalf("the stranger's open: %v", err)
	}
	inv, err := a.st.GetInvite(context.Background(), secretHash(mustToken(t, tok).Secret))
	if err != nil || inv.BoundKey != "" || inv.State != store.InviteIssued {
		t.Fatalf("the invite after it: %+v %v", inv, err)
	}
	wantUsed(t, a, pa.ID, 0, "")
	if got := a.text(pa.ID); !strings.Contains(got, c.id) {
		t.Fatalf("the refusal is not in the record:\n%s", got)
	}
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned {
		t.Fatalf("the named machine: %+v %v", o, err)
	}
	wantNodes(t, "members", a.state(room).Members, a.id, b.id)
}

// The daemon, not only the command, refuses a permission for longer than
// an hour without the id, and one that was not shown as it is given.
func TestAllowLongerThanAnHourNeedsTheIDInTheDaemon(t *testing.T) {
	_, _, a, b, room := allowPair(t)
	ctx := context.Background()
	ask := AllowAsk{Room: room, Lasts: 2 * time.Hour, Listen: "0.0.0.0:7423"}
	_, err := a.s.OfferAllow(ctx, ask)
	wantRefusal(t, "two hours, unnamed", err, ErrorInvalid, "full id")
	ask.Lasts = time.Hour
	o, err := a.s.OfferAllow(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.s.GiveAllow(ctx, ask, o.Allowance.Expires.Add(time.Hour), o.Text)
	wantRefusal(t, "a later end than offered", err, ErrorInvalid, "full id")
	_, err = a.s.GiveAllow(ctx, AllowAsk{Room: room, Places: 2, Listen: ask.Listen}, o.Allowance.Expires, o.Text)
	wantRefusal(t, "more than was shown", err, ErrorInvalid, "changed since it was shown")
	_, err = b.s.OfferAllow(ctx, AllowAsk{Join: true, Lasts: time.Minute})
	wantRefusal(t, "a join that names nobody", err, ErrorInvalid, "full id")
	if as, _ := a.st.Allowances(ctx); len(as) != 0 {
		t.Fatalf("stored: %+v", as)
	}
}

// Test 2 of the review: an invite of another admin is refused before
// anything is dialled, and one of the right admin for an admin, with
// history or with a link URL before it is accepted. The place stays free.
func TestAllowJoinRefusesAnotherAdminsInviteBeforeDialling(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	_, pb := ready(t, a, b, room)
	ctx := context.Background()
	c := newAllowSide(t, "c", clock, jn)
	_, err := b.allowedJoin(c.invite(c.create("trap"), RoleMember, false))
	wantRefusal(t, "another admin", err, ErrorNotAllowed, c.id)
	link, err := a.r.Invite(ctx, room, RoleMember, false, []string{addrOf(a.lnode), "https://a.example/x"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.allowedJoin(link.Token)
	wantRefusal(t, "a link URL", err, ErrorNotAllowed, whyLink)
	if b.dials != 0 {
		t.Fatalf("%d dials for invites refused as given", b.dials)
	}
	_, err = b.allowedJoin(a.invite(room, RoleAdmin, false))
	wantRefusal(t, "the admin role", err, ErrorNotAllowed, whyInviteTerms)
	_, err = b.allowedJoin(a.invite(room, RoleMember, true))
	wantRefusal(t, "history", err, ErrorNotAllowed, whyInviteTerms)
	if qs, _ := a.r.Requests(ctx); len(qs) != 0 {
		t.Fatalf("an invite was accepted: %+v", qs)
	}
	wantUsed(t, b, pb.ID, 0, "")
	if o, err := b.allowedJoin(a.allowedInvite(room)); err != nil || o.State != JoinStateSigned {
		t.Fatalf("the right invite: %+v %v", o, err)
	}
}

// Test 3 of the review, its second half: an admin invite, an ordinary one
// (made before the permission as well as after) and a rejoin wait for the
// person although a permission is open, and leave the place free.
func TestAllowLeavesOtherJoinsToThePerson(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	ctx := context.Background()
	before := a.invite(room, RoleMember, false)
	pa := a.give(AllowAsk{Room: room, Places: 3})
	a.netOn()
	for i, tok := range []string{before, a.invite(room, RoleAdmin, false), a.invite(room, RoleMember, true)} {
		c := newLNode(t, "c"+string(rune('0'+i)), clock)
		j := c.joiner(jn)
		c.preview(j, tok)
		if o := c.accept(j, tok, 0); o.State != JoinStateAccepted {
			t.Fatalf("invite %d: %+v", i, o)
		}
		if _, err := a.r.Confirm(ctx, a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	if a.r.signs != 0 {
		t.Fatal("something was signed")
	}
	join := func(n *lnode) JoinOutcome {
		tok, j := a.allowedInvite(room), n.joiner(jn)
		n.preview(j, tok)
		return n.accept(j, tok, time.Minute)
	}
	if o := join(b.lnode); o.State != JoinStateSigned {
		t.Fatalf("b: %+v", o)
	}
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	a.r.rooms[room].pulled = true
	join(b.lnode)
	if q := a.onlyRequest(room); q.Action != ActionRejoin {
		t.Fatalf("the rejoin: %+v", q)
	}
	wantUsed(t, a, pa.ID, 1, "")
	if x := a.record(pa.ID); x.Refusal != whyAction {
		t.Fatalf("refusal: %q", x.Refusal)
	}
}
