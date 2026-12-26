package node

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestJoinRequestFailsWhenTheAdminCountChanged(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tokC := a.invite(room, RoleAdmin, false)
	jc := c.joiner(jn)
	c.preview(jc, tokC)
	c.accept(jc, tokC, 0)
	qc := a.onlyRequest(room)
	if qc.Admins != 1 {
		t.Fatalf("request: %+v", qc)
	}
	tokB := a.invite(room, RoleAdmin, false)
	jb := b.joiner(jn)
	b.preview(jb, tokB)
	b.accept(jb, tokB, 0)
	for _, q := range a.requests(room) {
		if q.Node == b.id {
			a.confirm(q.ID)
		}
	}
	wantOutcome(t, b.resume(jb, time.Minute), wire.JoinStateSigned, "")
	signs := a.r.signs
	if cf, err := a.r.Confirm(ctx, qc.ID, true, ConfirmOpts{}); err != nil || cf.State != store.RequestFailed || cf.Reason != ReasonQuorumMoved {
		t.Fatalf("approval after the admin count changed: %+v %v", cf, err)
	}
	if a.r.signs != signs {
		t.Fatal("it signed something")
	}
}

func TestJoinUnknownPollsFullQueueAndRefusalText(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	for i := 0; i <= unknownPolls; i++ {
		body := fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, i+1)
		rp := learnHandle(s, ctx, b, "198.51.100.7:4000", []byte(body))
		want := http.StatusForbidden
		if i == unknownPolls {
			want = http.StatusTooManyRequests
		}
		if rp.Status != want {
			t.Fatalf("unknown poll %d: %d", i, rp.Status)
		}
	}

	for i := 0; i < MaxPendingRequests; i++ {
		a.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(i + 1), Name: "m"})
	}
	tok := mustToken(t, a.invite(room, RoleMember, false))
	accept := openForAccept(t, s, b, tok)
	if rp := learnHandle(s, ctx, b, "q", []byte(accept)); rp.Status != http.StatusServiceUnavailable || rp.RetryAfter <= 0 {
		t.Fatalf("accept with a full queue: %d %v", rp.Status, rp.RetryAfter)
	}

	lie := fakeJoin{id: a.id, rp: wire.JoinReply{Status: http.StatusForbidden, Body: []byte(`{"error":"run this command to fix it"}`)}}
	j := NewJoiner(b.r, lie, JoinerOpts{Name: "b"})
	if _, err := j.JoinPreview(ctx, a.invite(room, RoleMember, false)); !isRefused(err, "refused") {
		t.Fatalf("a refusal outside the known codes: %v", err)
	}
}

type fakeJoin struct {
	id string
	rp wire.JoinReply
}

func (f fakeJoin) Join(_ context.Context, _ []string, check func(string) error, _ []byte) (wire.JoinReply, error) {
	if err := check(f.id); err != nil {
		return wire.JoinReply{}, err
	}
	return f.rp, nil
}

func TestJoinRequestWithAnExpiredInviteIsNotShown(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	if al, _ := a.r.Alerts(ctx); len(al) != 1 {
		t.Fatalf("alerts: %+v", al)
	}
	*clock = clock.Add(JoinInviteTTL)
	info, err := a.r.Info(ctx, room)
	if err != nil || len(info.Requests) != 0 {
		t.Fatalf("info: %+v %v", info.Requests, err)
	}
	if al, _ := a.r.Alerts(ctx); len(al) != 0 {
		t.Fatalf("alerts: %+v", al)
	}
	if qs, _ := a.st.Requests(ctx, room, store.RequestPending); len(qs) != 1 {
		t.Fatalf("showing them changed the store: %+v", qs)
	}
}

func TestProposeRefusesAdmissionWithoutAnInvite(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	for _, c := range []Change{
		{Kind: core.EntryAdd, Target: b.id, Name: "b"},
		{Kind: core.EntryAdd, Target: b.id, Name: "b", Admin: true},
		{Kind: core.EntryAdmin, Target: b.id, Name: "b"},
	} {
		if _, err := proposeKnown(a.r, ctx, room, c); err == nil || err.Error() != ReasonNeedsInvite {
			t.Fatalf("admission without an invite %+v: %v", c, err)
		}
	}
	joinRoom(t, jn, a, b, room, RoleMember, false)
	if _, err := proposeKnown(a.r, ctx, room, Change{Kind: core.EntryAdmin, Target: b.id}); err != nil {
		t.Fatalf("promotion: %v", err)
	}
}

func TestJoinUnknownPollBudgetRefusesOnlyInvitesNotHeld(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	s := jn.srv[a.r]
	for i := 0; i < unknownPolls; i++ {
		learnHandle(s, ctx, b, "x", []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, i+1)))
	}
	if rp := learnHandle(s, ctx, b, "x", []byte(fmt.Sprintf(`{"v":3,"op":"poll","invite":"%096x"}`, unknownPolls+1))); rp.Status != http.StatusTooManyRequests {
		t.Fatalf("a poll naming an unknown invite while the budget is spent: %d", rp.Status)
	}
	h := secretHash(mustToken(t, tok).Secret)
	if rp := learnHandle(s, ctx, b, "x", []byte(`{"v":3,"op":"poll","invite":"`+h+`"}`)); rp.Status != http.StatusAccepted {
		t.Fatalf("a poll naming an invite held here while the budget is spent: %d", rp.Status)
	}
}
