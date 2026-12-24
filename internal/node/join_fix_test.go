package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type hookLink struct {
	joinLink
	before func(q wire.JoinRequest) error
	after  func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error)
}

func (l hookLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	var q wire.JoinRequest
	_ = json.Unmarshal(body, &q)
	if l.before != nil {
		if err := l.before(q); err != nil {
			return wire.JoinReply{}, err
		}
	}
	rp, err := l.joinLink.Join(ctx, addrs, check, body)
	if err == nil && l.after != nil {
		return l.after(q, rp)
	}
	return rp, err
}

func (n *lnode) hookedJoiner(jn *joinNet, l hookLink) *Joiner {
	l.joinLink = joinLink{jn, n}
	j := n.joiner(jn)
	j.t = l
	return j
}

var errJoinLost = errors.New("connection lost")

func TestJoinOldInviteCannotUndoALeave(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	tok1 := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok1)
	b.accept(j, tok1, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")

	tokX, tokY := a.invite(room, RoleMember, false), a.invite(room, RoleMember, false)
	if p := b.preview(j, tokX); !p.Member {
		t.Fatalf("a member's preview: %+v", p)
	}
	b.accept(j, tokX, 0)
	b.preview(j, tokY)
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if _, err := j.JoinAccept(ctx, tokY, previewOf(j, tokY), 0); !errors.Is(err, ErrRoomChanged) {
		t.Fatalf("accept of a preview made before the leave: %v", err)
	}
	a.confirm(a.onlyRequest(room).ID)
	if os := b.resume(b.joiner(jn), time.Minute); len(os) != 0 {
		t.Fatalf("a join ended by the leave resumed: %+v", os)
	}
	if b.r.rooms[room] != nil {
		t.Fatal("an approval that landed after the leave pinned the room again")
	}
	for _, tok := range []string{tok1, tokX} {
		if _, err := b.joiner(jn).JoinPreview(ctx, tok); !errors.Is(err, ErrInviteUsed) {
			t.Fatalf("an old invite previewed again: %v", err)
		}
	}
}

func TestJoinAcceptAnswerLostOrCrashBeforeSendingResumes(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()

	tok := a.invite(room, RoleMember, false)
	j := b.hookedJoiner(jn, hookLink{after: func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error) {
		if q.Op == wire.JoinAccept {
			return wire.JoinReply{}, errJoinLost
		}
		return rp, nil
	}})
	b.preview(j, tok)
	if _, err := j.JoinAccept(ctx, tok, previewOf(j, tok), 0); !errors.Is(err, errJoinLost) {
		t.Fatalf("accept: %v", err)
	}
	b.restart()
	wantOutcome(t, b.resume(b.joiner(jn), 0), wire.JoinStateAccepted, "")
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(b.joiner(jn), time.Minute), wire.JoinStateSigned, "")

	tok = a.invite(room, RoleMember, true)
	j = c.hookedJoiner(jn, hookLink{before: func(q wire.JoinRequest) error {
		if q.Op == wire.JoinAccept {
			return errJoinLost
		}
		return nil
	}})
	c.preview(j, tok)
	if _, err := j.JoinAccept(ctx, tok, previewOf(j, tok), 0); !errors.Is(err, errJoinLost) {
		t.Fatalf("accept: %v", err)
	}
	c.restart()
	wantOutcome(t, c.resume(c.joiner(jn), time.Minute), wire.JoinStatePreviewed, ReasonNotAccepted)
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("requests before the accept arrived: %+v", qs)
	}
	if o := c.accept(c.joiner(jn), tok, 0); o.State != wire.JoinStateAccepted {
		t.Fatalf("accept again: %+v", o)
	}
	if q := a.onlyRequest(room); q.Node != c.id || !q.History {
		t.Fatalf("request: %+v", q)
	}
}

func TestJoinRejoinWhoseTermsChangedIsRefused(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	joinRoom(t, jn, a, b, room, RoleMember, false)
	room2 := a.create("other")
	joinRoom(t, jn, a, c, room2, RoleMember, false)
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if err := c.r.Leave(ctx, room2); err != nil {
		t.Fatal(err)
	}

	tok := a.invite(room, RoleAdmin, true)
	jb := b.joiner(jn)
	p := b.preview(jb, tok)
	if !p.Member || p.Role != RoleMember || p.History {
		t.Fatalf("a member's preview: %+v", p)
	}
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	if o := b.accept(jb, tok, 0); o.State != wire.JoinStateRefused || o.Reason != wire.CodeRevoked {
		t.Fatalf("accept after the terms changed: %+v", o)
	}
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("requests: %+v", qs)
	}

	tok = a.invite(room2, RoleMember, false)
	jc := c.joiner(jn)
	c.preview(jc, tok)
	c.accept(jc, tok, 0)
	q := a.onlyRequest(room2)
	if q.Action != ActionRejoin || q.Role != RoleMember || q.History {
		t.Fatalf("rejoin request: %+v", q)
	}
	a.change(room2, Change{Kind: core.EntryAdmin, Target: c.id})
	if cf, err := a.r.Confirm(ctx, q.ID, true, ConfirmOpts{}); err != nil || cf.State != store.RequestFailed || cf.Reason != ReasonTermsMoved {
		t.Fatalf("approval after the terms changed: %+v %v", cf, err)
	}
	wantOutcome(t, c.resume(jc, time.Minute), wire.JoinStateRefused, wire.CodeRevoked)
}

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

func TestJoinExpiryAtWriteTimeAndConcurrentAccepts(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	accept := openForAccept(t, s, b, tok)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = learnHandle(s, ctx, b, fmt.Sprintf("s%d", i+1), []byte(accept)).Status
		}()
	}
	wg.Wait()
	if codes[0] != http.StatusAccepted || codes[1] != http.StatusAccepted || len(a.requests(room)) != 1 {
		t.Fatalf("concurrent accepts: %v, requests %d", codes, len(a.requests(room)))
	}
	q := a.onlyRequest(room)
	a.m.testHook = func(p string) error {
		if p == "ingest:apply" {
			*clock = clock.Add(JoinInviteTTL)
		}
		return nil
	}
	cf, err := a.r.Confirm(ctx, q.ID, true, ConfirmOpts{})
	a.m.testHook = nil
	if err != nil || cf.State != store.RequestFailed || cf.Reason != store.ReasonInviteExpired {
		t.Fatalf("approval after expiry: %+v %v", cf, err)
	}
	if slices.Contains(a.state(room).Members, b.id) {
		t.Fatal("an approval after expiry admitted the joiner")
	}
	poll := fmt.Sprintf(`{"v":3,"op":"poll","invite":%q}`, secretHash(tok.Secret))
	if rp := learnHandle(s, ctx, b, "s9", []byte(poll)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeExpired) {
		t.Fatalf("poll after expiry: %d", rp.Status)
	}
}

func openForAccept(t *testing.T, s *JoinServer, n *lnode, tok core.Token) string {
	t.Helper()
	rp := learnHandle(s, context.Background(), n, "s0", []byte(fmt.Sprintf(`{"v":3,"op":"open",%s,"name":%q}`,
		cred(tok, n.id), n.name)))
	var p wire.JoinAnswer
	if err := json.Unmarshal(rp.Body, &p); err != nil || rp.Status != http.StatusOK {
		t.Fatalf("open: %d", rp.Status)
	}
	return fmt.Sprintf(`{"v":3,"op":"accept",%s,"name":%q,"terms":%q}`, cred(tok, n.id), n.name,
		previewID(answerToPreview(t, p)))
}

func jsonHas(body []byte, code string) bool {
	var a wire.JoinAnswer
	return json.Unmarshal(body, &a) == nil && a.Error == code
}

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

func TestRoomListDropsRequestsForARoomLeftDuringRefresh(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	net := newJoinNet()
	net.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(net)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	pending, err := a.r.Requests(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending: %+v %v", pending, err)
	}
	if err := a.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	_, cards, err := a.r.listWithRequests(pending)
	if err != nil || len(cards) != 0 {
		t.Fatalf("after leaving: %+v %v", cards, err)
	}
}
