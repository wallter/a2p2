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

var errJoinLost = errors.New("connection lost")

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

func TestJoinAcceptNeedsTheApprovedPreviewIdentifier(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	joinRoom(t, jn, a, b, room, RoleMember, false)
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	p1 := b.preview(j, tok)
	if p1.ID == "" || p1.ID != previewID(p1) {
		t.Fatalf("preview id: %+v", p1)
	}
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	p2 := b.preview(j, tok)
	if p2.ID == p1.ID || p2.Role != RoleAdmin {
		t.Fatalf("second preview: %+v", p2)
	}
	if _, err := j.JoinAccept(ctx, tok, p1.ID, 0); !errors.Is(err, ErrPreviewChanged) {
		t.Fatalf("accept of a preview no longer stored: %v", err)
	}
	if o, err := j.JoinAccept(ctx, tok, p2.ID, 0); err != nil || o.State != wire.JoinStateSigned {
		t.Fatalf("accept: %+v %v", o, err)
	}
	if _, err := j.JoinPreview(ctx, tok); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("a preview after the accept: %v", err)
	}

	s := NewJoinServer(a.r)
	t2 := mustToken(t, a.invite(room, RoleMember, false))
	accept := func(terms string) wire.JoinReply {
		return learnHandle(s, ctx, c, "x", []byte(fmt.Sprintf(`{"v":3,"op":"accept",%s,"name":"c","terms":%q}`,
			cred(t2, c.id), terms)))
	}
	if rp := accept(fmt.Sprintf("%096x", 1)); rp.Status != http.StatusBadRequest {
		t.Fatalf("accept of an invite never opened: %d", rp.Status)
	}
	if rp := learnHandle(s, ctx, c, "x", []byte(fmt.Sprintf(`{"v":3,"op":"open",%s,"name":"c"}`, cred(t2, c.id)))); rp.Status != http.StatusOK {
		t.Fatalf("open: %d", rp.Status)
	}
	if rp := accept(fmt.Sprintf("%096x", 1)); rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeRevoked) {
		t.Fatalf("accept of terms never shown: %d", rp.Status)
	}
}

func TestJoinReportsTheRoleItsOwnLogShows(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	os := b.resume(j, time.Minute)
	if len(os) != 1 || os[0].State != wire.JoinStateSigned || os[0].Role != RoleAdmin || os[0].History || os[0].Note == "" {
		t.Fatalf("outcome: %+v", os)
	}
	sameState(t, "a and b", a.state(room), b.state(room))
}

func TestJoinExpiryClockIsReadInsideTheWrite(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	ctx := context.Background()
	s := NewJoinServer(a.r)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	rp := learnHandle(s, ctx, b, "x", []byte(fmt.Sprintf(`{"v":3,"op":"open",%s,"name":"b"}`, cred(tok, b.id))))
	var p wire.JoinAnswer
	if err := jsonDecode(rp.Body, &p); err != nil || rp.Status != http.StatusOK {
		t.Fatalf("open: %d", rp.Status)
	}
	terms := previewID(answerToPreview(t, p))

	a.m.testHook = func(p string) error {
		if p == "join:accept" {
			*clock = clock.Add(JoinInviteTTL)
		}
		return nil
	}
	rp = learnHandle(s, ctx, b, "x", []byte(fmt.Sprintf(`{"v":3,"op":"accept",%s,"name":"b","terms":%q}`,
		cred(tok, b.id), terms)))
	a.m.testHook = nil
	if rp.Status != http.StatusForbidden || !jsonHas(rp.Body, wire.CodeExpired) {
		t.Fatalf("accept that waited past the expiry: %d", rp.Status)
	}
	if qs := a.requests(room); len(qs) != 0 {
		t.Fatalf("requests: %+v", qs)
	}
}

func TestJoinStaleViewsReportWhatIsRecorded(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ctx := context.Background()
	joinRoom(t, jn, a, b, room, RoleMember, false)
	tok := a.invite(room, RoleMember, false)
	var once sync.Once
	j := b.hookedJoiner(jn, hookLink{after: func(q wire.JoinRequest, rp wire.JoinReply) (wire.JoinReply, error) {
		if q.Op == wire.JoinAccept {
			once.Do(func() {
				if err := b.r.Leave(ctx, room); err != nil {
					t.Error(err)
				}
			})
		}
		return rp, nil
	}})
	b.preview(j, tok)
	if o := b.accept(j, tok, 0); o.State != wire.JoinStateRefused || o.Reason != ReasonJoinLeft {
		t.Fatalf("a join whose room was left while it polled: %+v", o)
	}
	c := newLNode(t, "c", clock)
	jc := c.joiner(jn)
	tok = a.invite(room, RoleMember, false)
	c.preview(jc, tok)
	c.accept(jc, tok, 0)
	qs, err := a.r.Requests(ctx)
	if err != nil || len(qs) != 1 || !qs[0].Deadline.Equal(clock.Add(JoinInviteTTL)) {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	*clock = clock.Add(JoinInviteTTL)
	if _, err := a.r.Requests(ctx); err != nil {
		t.Fatal(err)
	}
	if cf, err := a.r.Confirm(ctx, qs[0].ID, true, ConfirmOpts{}); err != nil || cf.State != store.RequestFailed || cf.Reason != store.ReasonInviteExpired {
		t.Fatalf("confirming an expired request: %+v %v", cf, err)
	}
}

func TestJoinConcurrentAcceptsForTheLastRequestSlot(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	room := a.create("team")
	ctx := context.Background()
	for i := 0; i < MaxPendingRequests-1; i++ {
		if _, err := proposeAnyKnown(a.r, ctx, room, Change{Kind: core.EntryAdd, Target: fakeNode(i + 1), Name: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	s := NewJoinServer(a.r)
	var codes [2]int
	var wg sync.WaitGroup
	for i, n := range []*lnode{b, c} {
		tok := mustToken(t, a.invite(room, RoleMember, false))
		rp := learnHandle(s, ctx, n, "x", []byte(fmt.Sprintf(`{"v":3,"op":"open",%s,"name":%q}`, cred(tok, n.id), n.name)))
		var p wire.JoinAnswer
		if err := jsonDecode(rp.Body, &p); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"v":3,"op":"accept",%s,"name":%q,"terms":%q}`, cred(tok, n.id), n.name,
			previewID(answerToPreview(t, p)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = learnHandle(s, ctx, n, "x", []byte(body)).Status
		}()
	}
	wg.Wait()
	slices.Sort(codes[:])
	if codes != [2]int{http.StatusAccepted, http.StatusServiceUnavailable} {
		t.Fatalf("accepts: %v", codes)
	}
}

func TestJoinBootstrapRaceInBothConfirmationOrders(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"b", "c"} {
		t.Run(first+" first", func(t *testing.T) {
			clock := lclock()
			a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
			jn := newJoinNet()
			jn.serve(a)
			room := a.create("team")
			ctx := context.Background()
			win, lose := b, c
			if first == "c" {
				win, lose = c, b
			}
			jw, jl := win.joiner(jn), lose.joiner(jn)
			tw, tl := a.invite(room, "", false), a.invite(room, "", false)
			win.preview(jw, tw)
			lose.preview(jl, tl)
			win.accept(jw, tw, 0)
			lose.accept(jl, tl, 0)
			var qw, ql store.Request
			for _, q := range a.requests(room) {
				if q.Node == win.id {
					qw = q
				} else {
					ql = q
				}
			}
			a.confirm(qw.ID)
			if cf, err := a.r.Confirm(ctx, ql.ID, true, ConfirmOpts{}); err != nil || cf.State != store.RequestFailed || cf.Reason != ReasonQuorumMoved {
				t.Fatalf("the loser: %+v %v", cf, err)
			}
			wantOutcome(t, win.resume(jw, time.Minute), wire.JoinStateSigned, "")
			wantOutcome(t, lose.resume(jl, time.Minute), wire.JoinStateRefused, wire.CodeRevoked)

			tl = a.invite(room, "", false)
			jl = lose.joiner(jn)
			lose.preview(jl, tl)
			lose.accept(jl, tl, 0)
			q := a.onlyRequest(room)
			if q.Kind != string(core.EntryAdd) || q.Action != ActionAdmitAdmin {
				t.Fatalf("the fresh request: %+v", q)
			}
			a.confirm(q.ID)
			win.pull(room, a)
			win.confirm(win.onlyRequest(room).ID)
			a.pull(room, win)
			os := lose.resume(jl, time.Minute)
			if len(os) != 1 || os[0].State != wire.JoinStateSigned {
				t.Fatalf("outcome: %+v", os)
			}
			lose.pull(room, a)
			wantNodes(t, "admins", a.state(room).Admins, a.id, b.id, c.id)
			sameState(t, "a and the third", a.state(room), lose.state(room))
		})
	}
}
