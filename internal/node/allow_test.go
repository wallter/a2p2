package node

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// allowSide is a machine with its surfaces, networking as its store
// records it, and a count of what it dialled.
type allowSide struct {
	*lnode
	jn    *joinNet
	s     *Surface
	dials int
}

type countingJoin struct {
	joinLink
	n *int
}

func (c countingJoin) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	*c.n++
	return c.joinLink.Join(ctx, addrs, check, body)
}

func newAllowSide(t *testing.T, name string, clock *time.Time, jn *joinNet) *allowSide {
	a := &allowSide{lnode: newLNode(t, name, clock), jn: jn}
	a.surface()
	return a
}

// surface opens the surfaces as a run of the daemon does: with the
// networking decided last.
func (a *allowSide) surface() {
	a.t.Helper()
	ctx := context.Background()
	net, err := LoadNetwork(ctx, a.st)
	if err != nil {
		a.t.Fatal(err)
	}
	j := a.joiner(a.jn)
	j.t = countingJoin{joinLink{a.jn, a.lnode}, &a.dials}
	a.s, err = OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: a.name, Joiner: j, Network: net,
		Addrs: func() []string {
			if net.State == NetworkOn {
				return []string{addrOf(a.lnode)}
			}
			return nil
		}})
	if err != nil {
		a.t.Fatal(err)
	}
	a.jn.serve(a.lnode)
}

// again is a restart of the daemon, with its first look at the permissions.
func (a *allowSide) again() {
	a.t.Helper()
	a.restart()
	a.surface()
	a.settle()
}

func (a *allowSide) settle() {
	a.t.Helper()
	if err := a.s.SettleAllowances(context.Background()); err != nil {
		a.t.Fatal(err)
	}
	if err := a.r.DecideAllowed(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

func (a *allowSide) give(ask AllowAsk) AllowanceView {
	a.t.Helper()
	if !ask.Join && ask.Listen == "" {
		ask.Listen = "0.0.0.0:7423"
	}
	o, err := a.s.OfferAllow(context.Background(), ask)
	if err != nil {
		a.t.Fatalf("%s offer: %v", a.name, err)
	}
	v, err := a.s.GiveAllow(context.Background(), ask, o.Allowance.Expires, o.Text)
	if err != nil {
		a.t.Fatalf("%s give: %v", a.name, err)
	}
	return v
}

// netOn turns networking on under the permission and applies it.
func (a *allowSide) netOn() Network {
	a.t.Helper()
	n, err := a.s.AllowedNet(context.Background(), "claude-a2p2", Network{})
	if err != nil {
		a.t.Fatalf("%s net: %v", a.name, err)
	}
	a.surface()
	return n
}

func (a *allowSide) allowedInvite(room string) string {
	a.t.Helper()
	inv, err := a.s.AllowedInvite(context.Background(), "claude-a2p2", room)
	if err != nil {
		a.t.Fatalf("%s invite: %v", a.name, err)
	}
	return inv.Token
}

func (a *allowSide) record(id string) store.Allowance {
	a.t.Helper()
	x, err := a.st.GetAllowance(context.Background(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	return x
}

func (a *allowSide) text(id string) string {
	a.t.Helper()
	vs, err := a.s.Allowances(context.Background())
	if err != nil {
		a.t.Fatal(err)
	}
	for _, v := range vs {
		if v.ID == id {
			return v.Title + "\n" + strings.Join(v.Lines, "\n")
		}
	}
	a.t.Fatalf("no permission %s", id)
	return ""
}

func wantUsed(t *testing.T, a *allowSide, id string, used int, why string) {
	t.Helper()
	if x := a.record(id); x.Used != used || x.Why != why {
		t.Fatalf("permission: used %d, ended %q (refused: %s); want %d, %q", x.Used, x.Why, x.Refusal, used, why)
	}
}

func wantRefusal(t *testing.T, what string, err error, code, text string) {
	t.Helper()
	var ue *UserError
	if !errors.As(err, &ue) || ue.CodeOf() != code || !strings.Contains(ue.Msg, text) {
		t.Fatalf("%s: %v, want %s %q", what, err, code, text)
	}
}

// allowPair is two machines, networking off, with a room on a.
func allowPair(t *testing.T) (clock *time.Time, jn *joinNet, a, b *allowSide, room string) {
	clock, jn = lclock(), newJoinNet()
	a, b = newAllowSide(t, "a", clock, jn), newAllowSide(t, "b", clock, jn)
	return clock, jn, a, b, a.create("gpu")
}

// ready gives both permissions, for days with both ids, and turns
// networking on with them.
func ready(t *testing.T, a, b *allowSide, room string) (pa, pb AllowanceView) {
	t.Helper()
	pa = a.give(AllowAsk{Room: room, Machines: []string{b.id}, Lasts: 3 * 24 * time.Hour})
	pb = b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 3 * 24 * time.Hour})
	a.netOn()
	b.netOn()
	return pa, pb
}

func (a *allowSide) allowedJoin(token string) (JoinOutcome, error) {
	return a.s.AllowedJoin(context.Background(), "codex-b", token, time.Minute)
}

// hook sets testHook for the rest of the test.
func hook(t *testing.T, at string, fn func() error) {
	t.Helper()
	testHook = func(p string) error {
		if p == at {
			return fn()
		}
		return nil
	}
	t.Cleanup(func() { testHook = nil })
}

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

// Test 4 of the review. Whatever falls between the accept and the signing,
// nothing is signed that the permission does not cover at that moment, the
// place stays free, and the join waits for the person.
func TestAllowWhatEndsThePermissionBeforeSigning(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		do   func(a *allowSide, clock *time.Time)
		why  string
	}{
		{"its time passes", func(_ *allowSide, c *time.Time) { *c = c.Add(time.Minute) }, store.EndedTime},
		{"the clock is set back", func(_ *allowSide, c *time.Time) { *c = c.Add(-time.Hour) }, store.EndedClock},
		{"a person stops it", func(a *allowSide, _ *time.Time) {
			if _, err := a.s.StopAllow(ctx, ""); err != nil {
				a.t.Fatal(err)
			}
		}, store.EndedStopped},
		{"a person turns networking off", func(a *allowSide, _ *time.Time) {
			if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
				a.t.Fatal(err)
			}
		}, store.EndedNetOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock, _, a, b, room := allowPair(t)
			pa := a.give(AllowAsk{Room: room, Lasts: time.Hour})
			b.give(AllowAsk{Join: true, Machines: []string{a.id}, Lasts: 24 * time.Hour})
			a.netOn()
			b.netOn()
			*clock = clock.Add(55 * time.Minute)
			a.settle() // a minute's tick: the latest time is noted
			tok := a.allowedInvite(room)
			*clock = clock.Add(4*time.Minute + 30*time.Second)
			hook(t, "allow:sign", func() error { tc.do(a, clock); return nil })
			if o, err := b.s.AllowedJoin(ctx, "b", tok, 0); err != nil || o.State != JoinStateAccepted && o.State != JoinStateExpired {
				t.Fatalf("join: %+v %v", o, err)
			}
			testHook = nil
			a.settle()
			wantUsed(t, a, pa.ID, 0, tc.why)
			wantNodes(t, "members", a.state(room).Members, a.id)
			if len(a.r.rooms[room].ents) != 1 {
				t.Fatal("an entry was stored")
			}
		})
	}
}

// A crash between the accept and the approval leaves the join waiting; the
// next start decides it again, and uses one place.
func TestAllowCrashBetweenAcceptAndSigningIsDecidedAtStart(t *testing.T) {
	_, _, a, b, room := allowPair(t)
	pa, pb := ready(t, a, b, room)
	tok := a.allowedInvite(room)
	hook(t, "allow:sign", func() error { return errors.New("crash") })
	if o, err := b.s.AllowedJoin(context.Background(), "b", tok, 0); err != nil || o.State != JoinStateAccepted {
		t.Fatalf("join: %+v %v", o, err)
	}
	wantUsed(t, a, pa.ID, 0, "")
	// While it waits, its place has an open invite: no second one is made,
	// and b accepts no other.
	_, err := a.s.AllowedInvite(context.Background(), "x", room)
	wantRefusal(t, "a second invite", err, ErrorNotAllowed, whyInviteOpen)
	testHook = nil
	a.again()
	wantUsed(t, a, pa.ID, 1, store.EndedUsed)
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned {
		t.Fatalf("after the restart: %+v %v", o, err)
	}
	wantUsed(t, b, pb.ID, 1, store.EndedUsed)
	a.again()
	wantUsed(t, a, pa.ID, 1, store.EndedUsed)
	_, err = a.s.AllowedInvite(context.Background(), "x", room)
	wantRefusal(t, "an invite once used up", err, ErrorNoPermission, "a person must allow this")
}

// The count and the end hold across a restart and a clock moved either
// way: an invite made before the restart is refused after the end.
func TestAllowEndHoldsAcrossARestartAndAClockChange(t *testing.T) {
	for _, move := range []time.Duration{73 * time.Hour, -24 * time.Hour} {
		clock, _, a, b, room := allowPair(t)
		pa, _ := ready(t, a, b, room)
		tok := a.allowedInvite(room)
		start := *clock
		*clock = clock.Add(move)
		a.again()
		*clock = start // the clock put right again does not open it again
		a.again()
		if x := a.record(pa.ID); x.Open() {
			t.Fatalf("moved %v: still open", move)
		}
		if o, err := b.allowedJoin(tok); err == nil && o.State == JoinStateSigned {
			t.Fatalf("moved %v: joined", move)
		}
		wantNodes(t, "members", a.state(room).Members, a.id)
	}
}

// Networking turned on under a permission that ends unused goes back to
// off, not while a join under it waits, and not once the person decided
// about networking; used, it stays on.
func TestAllowNetworkingGoesBackToOffWhenUnused(t *testing.T) {
	ctx := context.Background()
	netOf := func(a *allowSide) string {
		n, err := LoadNetwork(ctx, a.st)
		if err != nil {
			a.t.Fatal(err)
		}
		return n.State
	}
	clock, _, a, b, room := allowPair(t)
	pa, _ := ready(t, a, b, room)
	if _, err := a.s.AllowedNet(ctx, "x", Network{}); err != nil || netOf(a) != NetworkOn {
		t.Fatalf("networking on already: %v", err)
	}
	_, err := a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:9"})
	wantRefusal(t, "on already, at another port", err, ErrorNotAllowed, whyNetTerms)
	*clock = clock.Add(3 * 24 * time.Hour)
	a.settle()
	b.settle()
	if netOf(a) != NetworkOff || netOf(b) != NetworkOff {
		t.Fatalf("after the end: %s, %s", netOf(a), netOf(b))
	}
	if got := a.text(pa.ID); !strings.Contains(got, "off again") || !strings.Contains(got, "not used") {
		t.Fatalf("record:\n%s", got)
	}
	a.surface()
	a.give(AllowAsk{Room: room})
	_, err = a.s.AllowedNet(ctx, "x", Network{State: NetworkOn, Listen: "0.0.0.0:9"})
	wantRefusal(t, "another port", err, ErrorNotAllowed, whyNetTerms)
	a.netOn()
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOn, Listen: "0.0.0.0:7423"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.StopAllow(ctx, ""); err != nil || netOf(a) != NetworkOn {
		t.Fatalf("the person's own decision was undone: %v", err)
	}
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
		t.Fatal(err)
	}
	a.surface()
	a.give(AllowAsk{Room: room})
	if _, err := a.s.SetNetwork(ctx, Network{State: NetworkOff}, ""); err != nil {
		t.Fatal(err)
	}
	_, err = a.s.AllowedNet(ctx, "x", Network{})
	wantRefusal(t, "after the person's net off", err, ErrorNoPermission, "a person must allow this")
}

// A second permission keeps the networking the first turned on: it stays
// while the second is open, for its own invite, stays once that was used,
// and goes back to off when neither was.
func TestAllowNetworkingStaysWhileAnotherPermissionIsOpen(t *testing.T) {
	ctx := context.Background()
	for _, used := range []bool{true, false} {
		clock, _, a, b, room := allowPair(t)
		a.give(AllowAsk{Room: room})
		b.give(AllowAsk{Join: true, Machines: []string{a.id}})
		a.netOn()
		b.netOn()
		a.give(AllowAsk{Room: room, Machines: []string{b.id}}) // replaces the first, unused
		a.settle()
		if n, _ := LoadNetwork(ctx, a.st); n.State != NetworkOn {
			t.Fatal("networking was turned off under an open permission")
		}
		want := NetworkOff
		if used {
			want = NetworkOn
			if o, err := b.allowedJoin(a.allowedInvite(room)); err != nil || o.State != JoinStateSigned {
				t.Fatalf("join: %+v %v", o, err)
			}
		}
		*clock = clock.Add(2 * time.Hour)
		a.settle()
		if n, _ := LoadNetwork(ctx, a.st); n.State != want {
			t.Fatalf("used %v: networking is %s", used, n.State)
		}
	}
}

// A machine that was removed, a room with a second admin and a log not
// caught up with leave the join to the person; once caught up, the next
// look approves it, within its invite's 10 minutes.
func TestAllowWaitsForThePersonWhenTheRoomSaysSo(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	ctx := context.Background()
	joinRoom(t, jn, a.lnode, b.lnode, room, RoleMember, false)
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	_, err := a.s.OfferAllow(ctx, AllowAsk{Room: room, Machines: []string{b.id}, Listen: "0.0.0.0:7423"})
	wantRefusal(t, "a removed machine named", err, ErrorNotAllowed, "is, or was, a member")
	pa := a.give(AllowAsk{Room: room, Places: 2})
	a.netOn()
	accept := func(n *lnode) {
		t.Helper()
		tok, j := a.allowedInvite(room), n.joiner(jn)
		n.preview(j, tok)
		n.accept(j, tok, 0)
	}
	accept(b.lnode)
	if x := a.record(pa.ID); x.Used != 0 || x.Refusal != whyKnown {
		t.Fatalf("the removed machine: %+v", x)
	}
	if _, err := a.r.Confirm(ctx, a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	c, d := newLNode(t, "c", clock), newLNode(t, "d", clock)
	accept(c)
	wantUsed(t, a, pa.ID, 1, "")
	a.again() // not caught up with c's copy since this start
	accept(d)
	if x := a.record(pa.ID); x.Used != 1 || x.Refusal != whyNotCaughtUp {
		t.Fatalf("not caught up: %+v", x)
	}
	refusals := a.record(pa.ID).Refusals
	a.settle()
	if got := a.record(pa.ID).Refusals; got != refusals {
		t.Fatalf("the same answer was noted again: %d, %d", refusals, got)
	}
	a.r.rooms[room].pulled = true
	a.settle()
	wantUsed(t, a, pa.ID, 2, store.EndedUsed)
	a.change(room, Change{Kind: core.EntryAdmin, Target: c.id})
	_, err = a.s.OfferAllow(ctx, AllowAsk{Room: room, Listen: "0.0.0.0:7423"})
	wantRefusal(t, "a second admin", err, ErrorNotAllowed, "one admin is this computer")
}

// A person's own acts end a permission: a second one for the room, a
// removal, leaving the room. A join they confirm themselves has the place
// its invite was for.
func TestAllowEndedByThePersonsOwnActs(t *testing.T) {
	clock, jn, a, b, room := allowPair(t)
	ctx := context.Background()
	first := a.give(AllowAsk{Room: room})
	second := a.give(AllowAsk{Room: room})
	wantUsed(t, a, first.ID, 0, store.EndedReplaced)
	a.netOn()
	tok, j := a.allowedInvite(room), b.joiner(jn)
	hook(t, "allow:sign", func() error { return errors.New("not now") })
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantUsed(t, a, second.ID, 1, store.EndedUsed)
	if got := a.text(second.ID); !strings.Contains(got, "confirmed by you") {
		t.Fatalf("record:\n%s", got)
	}
	a.r.rooms[room].pulled = true
	third := a.give(AllowAsk{Room: room})
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	wantUsed(t, a, third.ID, 0, store.EndedRemoval)
	fourth := a.give(AllowAsk{Room: room})
	*clock = clock.Add(time.Minute)
	if err := a.s.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, a, fourth.ID, 0, store.EndedLeft)
}

// Test 5 of the review: after seven days away everything is still shown,
// in status and as alerts, until dismissed, and what happens after a
// dismissal is shown again.
func TestAllowRecordIsShownUntilDismissed(t *testing.T) {
	clock, _, a, b, room := allowPair(t)
	ctx := context.Background()
	other := a.create("other")
	pa, _ := ready(t, a, b, room)
	unused := a.give(AllowAsk{Room: other})
	alerts := func() (ids []string, text string) {
		t.Helper()
		as, err := a.s.Alerts(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range as {
			if x.Kind == AlertPermission {
				ids, text = append(ids, x.ID), text+x.Text+"\n"
			}
		}
		return ids, text
	}
	if ids, _ := alerts(); !slices.Equal(ids, []string{unused.ID, pa.ID}) {
		t.Fatalf("new permissions are not announced: %v", ids)
	}
	if err := a.s.DismissAllow(ctx, pa.ID, a.record(pa.ID).Rev); err != nil {
		t.Fatal(err)
	}
	if ids, _ := alerts(); !slices.Equal(ids, []string{unused.ID}) {
		t.Fatalf("after a dismissal: %v", ids)
	}
	stale := a.record(pa.ID).Rev
	tok := a.allowedInvite(room)
	if ids, _ := alerts(); len(ids) != 2 {
		t.Fatalf("an invite made after a dismissal is not shown: %v", ids)
	}
	if o, err := b.allowedJoin(tok); err != nil || o.State != JoinStateSigned {
		t.Fatalf("join: %+v %v", o, err)
	}
	*clock = clock.Add(7 * 24 * time.Hour)
	a.again()
	if err := a.s.DismissAllow(ctx, pa.ID, stale); err != nil { // a page that showed the record before the join
		t.Fatal(err)
	}
	ids, text := alerts()
	if !slices.Equal(ids, []string{unused.ID, pa.ID}) {
		t.Fatalf("after seven days: %v", ids)
	}
	for _, w := range []string{b.id, "listens on 0.0.0.0:7423", "not used", store.EndedTime, store.EndedUsed} {
		if !strings.Contains(text, w) {
			t.Errorf("the alerts lack %q:\n%s", w, text)
		}
	}
	st, err := a.s.Status(ctx)
	if err != nil || len(st.Allowances) != 2 {
		t.Fatalf("status: %+v %v", st.Allowances, err)
	}
	for _, id := range ids {
		if err := a.s.DismissAllow(ctx, id, a.record(id).Rev); err != nil {
			t.Fatal(err)
		}
	}
	if ids, _ := alerts(); len(ids) != 0 {
		t.Fatalf("after dismissing all: %v", ids)
	}
	if st, _ := a.s.Status(ctx); len(st.Allowances) != 0 {
		t.Fatalf("status after dismissing all: %+v", st.Allowances)
	}
}
