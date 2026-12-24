package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type rewriteLink struct {
	joinLink
	fn    func(*wire.JoinAnswer)
	mu    sync.Mutex
	shown map[string]string
}

func newRewriteLink(jn *joinNet, from *lnode, fn func(*wire.JoinAnswer)) *rewriteLink {
	return &rewriteLink{joinLink: joinLink{jn, from}, fn: fn, shown: map[string]string{}}
}

func (l *rewriteLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	var q wire.JoinRequest
	if json.Unmarshal(body, &q) == nil && q.Op == wire.JoinAccept {
		l.mu.Lock()
		if real, ok := l.shown[q.Terms]; ok {
			q.Terms = real
			body, _ = json.Marshal(q)
		}
		l.mu.Unlock()
	}
	rp, err := l.joinLink.Join(ctx, addrs, check, body)
	if err != nil {
		return rp, err
	}
	var a wire.JoinAnswer
	if json.Unmarshal(rp.Body, &a) != nil || a.Room == nil {
		return rp, nil
	}
	real, _ := answerPreview(rp, a, a.Admin)
	l.fn(&a)
	if a.State == wire.JoinStatePreviewed {
		if seen, err := answerPreview(rp, a, a.Admin); err == nil {
			l.mu.Lock()
			l.shown[seen.ID] = real.ID
			l.mu.Unlock()
		}
	}
	rp.Body, _ = json.Marshal(a)
	return rp, nil
}

func (n *lnode) linkJoiner(l wire.JoinTransport) *Joiner {
	return NewJoiner(n.r, l, JoinerOpts{Name: n.name, Addrs: func() []string { return []string{addrOf(n)} },
		Sleep: func(ctx context.Context, d time.Duration) error {
			*n.clock = n.clock.Add(d)
			return ctx.Err()
		}})
}

func (n *lnode) pulled(room string) bool {
	n.r.mu.Lock()
	defer n.r.mu.Unlock()
	rl := n.r.rooms[room]
	return rl != nil && rl.pulled
}

func (n *lnode) logRows(room string) int {
	n.t.Helper()
	rows, err := n.st.Log(context.Background(), room)
	if err != nil {
		n.t.Fatal(err)
	}
	return len(rows)
}

func TestJoinAnswerFromANonMemberCannotWriteIntoAHeldRoom(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, x := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "x", clock)
	m, v := newLNode(t, "m", clock), newLNode(t, "v", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(x)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, "", false)
	joinRoom(t, jn, a, x, room, "", false)
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	x.pull(room, a)
	wantNodes(t, "admins", x.state(room).Admins, a.id, b.id, x.id)
	joinRoom(t, jn, a, m, room, RoleMember, false)
	joinRoom(t, jn, a, v, room, RoleMember, false)
	x.pull(room, a)

	a.change(room, Change{Kind: core.EntryRemove, Target: x.id})
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	v.pull(room, a)
	wantNodes(t, "v's members", v.state(room).Members, a.id, b.id, m.id, v.id)
	x.change(room, Change{Kind: core.EntryRemove, Target: m.id})

	v.restart()
	if v.pulled(room) {
		t.Fatal("pulled after a restart")
	}
	rows := v.logRows(room)
	tok := x.invite(room, RoleMember, false)
	j := v.joiner(jn)
	if p := v.preview(j, tok); p.Label != "team" {
		t.Fatalf("preview: %+v", p)
	}
	v.accept(j, tok, 0)
	x.confirm(x.onlyRequest(room).ID)
	wantOutcome(t, v.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinServerNotMember)
	wantNodes(t, "v's members after", v.state(room).Members, a.id, b.id, m.id, v.id)
	if got := v.logRows(room); got != rows {
		t.Fatalf("v's log has %d rows, had %d", got, rows)
	}
	if v.pulled(room) {
		t.Fatal("a join answer from a removed admin opened the not_caught_up gate")
	}

	v.pull(room, a)
	if !v.pulled(room) {
		t.Fatal("a pull from a member did not catch up")
	}
}

func TestJoinWithEmptyHeadsDoesNotCountAsCaughtUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	b.restart()

	strip := newRewriteLink(jn, b, func(an *wire.JoinAnswer) { an.Heads = nil })
	j := b.linkJoiner(strip)
	tok := a.invite(room, RoleMember, false)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if b.pulled(room) {
		t.Fatal("an answer with no heads opened the not_caught_up gate")
	}

	j = b.joiner(jn)
	tok = a.invite(room, RoleMember, false)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if !b.pulled(room) {
		t.Fatal("a join through a member with its heads did not catch up")
	}
}

func TestJoinPreviewOfAHeldRoomWithAnotherLabelIsRefusedAsAChange(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	j := b.linkJoiner(newRewriteLink(jn, b, func(an *wire.JoinAnswer) { an.Room.Label = "a-new-project" }))
	_, err := j.JoinPreview(context.Background(), a.invite(room, RoleMember, false))
	if err == nil || !strings.Contains(err.Error(), "held here as") || !strings.Contains(err.Error(), "team") {
		t.Fatalf("preview of a held room under another label: %v", err)
	}
}

func TestJoinWhoseCreateEntryLabelDiffersFromThePreviewIsRefused(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	for _, created := range []string{"team", LocalLabel} {
		room := a.create(created)
		j := b.linkJoiner(newRewriteLink(jn, b, func(an *wire.JoinAnswer) { an.Room.Label = "trusted" }))
		tok := a.invite(room, RoleMember, false)
		if p := b.preview(j, tok); p.Label != "trusted" {
			t.Fatalf("preview: %+v", p)
		}
		b.accept(j, tok, 0)
		a.confirm(a.onlyRequest(room).ID)
		got := b.resume(j, time.Minute)
		if len(got) != 1 || got[0].State != wire.JoinStateRefused || !strings.Contains(got[0].Reason, "as the preview showed") {
			t.Fatalf("%s: outcome %+v", created, got)
		}
		if _, held, _ := b.st.RoomGen(context.Background(), room); held {
			t.Fatalf("%s: the room is held after a refused join", created)
		}
	}
}

func TestJoinOfARoomLabelledLocalOrWithControlsIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	for _, label := range []string{LocalLabel, "Local", " local", "ops\u202e\x1b[2K", "ops\u200b", "ops\nfine", "op\u200cs"} {
		room := a.create(label)
		_, err := b.joiner(jn).JoinPreview(ctx, a.invite(room, RoleMember, false))
		if err == nil || !strings.Contains(err.Error(), "cannot be joined here") {
			t.Fatalf("%q: preview %v", label, err)
		}
	}

	room := a.create(LocalLabel)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	var server string
	j := b.joiner(jn)
	rp, an, err := j.call(ctx, tok.Addrs, fingerprintCheck(tok, &server), wire.JoinRequest{Op: wire.JoinOpen, Invite: secretHash(tok.Secret), Proof: j.proof(tok)})
	if err != nil {
		t.Fatal(err)
	}
	p, err := answerPreview(rp, an, server)
	if err != nil {
		t.Fatal(err)
	}
	h := secretHash(tok.Secret)
	if _, _, err := b.st.AddJoin(ctx, store.Join{Invite: h, Room: p.Room, Label: p.Label, CreateID: p.Create, Role: p.Role,
		History: p.History, Admin: p.Admin, Addrs: tok.Addrs, Expires: p.Expires, Created: *clock}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.call(ctx, tok.Addrs, func(string) error { return nil },
		wire.JoinRequest{Op: wire.JoinAccept, Invite: secretHash(tok.Secret), Proof: j.proof(tok), Terms: p.ID}); err != nil {
		t.Fatal(err)
	}
	a.confirm(a.onlyRequest(room).ID)
	got := b.resume(j, time.Minute)
	if len(got) != 1 || got[0].State != wire.JoinStateRefused || !strings.Contains(got[0].Reason, "reads as local") {
		t.Fatalf("outcome %+v", got)
	}
	if _, held, _ := b.st.RoomGen(ctx, room); held {
		t.Fatal("the room labelled local is held")
	}

	for _, label := range []string{"équipe \U0001F469\u200d\U0001F4BB \u2764\ufe0f", "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645", "\u0915\u094d\u200d\u0937"} {
		room = a.create(label)
		joinRoom(t, jn, a, b, room, RoleMember, false)
		if info, err := b.r.Info(ctx, room); err != nil || info.Label != label {
			t.Fatalf("%q: info %+v %v", label, info, err)
		}
	}
}

func TestStoredRoomLabelledLocalStillOpensAndIsNotShownAsTheLocalRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	y := newLNode(t, "y", clock)
	room := y.create(LocalLabel)
	e := newSurf(t)
	y.r.mu.Lock()
	rl := y.r.rooms[room]
	create := rl.ents[rl.createID].Wire()
	y.r.mu.Unlock()
	if _, err := e.s.r.PinRoom(ctx, create); err != nil {
		t.Fatal(err)
	}
	e.restart()
	if qs := e.s.r.Quarantined(); len(qs) != 0 {
		t.Fatalf("set aside: %+v", qs)
	}
	if _, err := e.s.r.State(room); err != nil {
		t.Fatalf("the room does not load: %v", err)
	}
	if lr, err := e.st.LogRoom(ctx, room); err != nil || lr.Label != LocalLabel {
		t.Fatalf("stored label %q %v: it must stay as signed", lr.Label, err)
	}
	if id, err := e.s.ResolveRoom(ctx, LocalLabel); err != nil || id != e.s.local {
		t.Fatalf("local resolves to %q %v, want this machine's local room %q", id, err, e.s.local)
	}
	shown, err := e.s.roomLabel(ctx, room)
	if err != nil || shown != LocalLabel+"#"+roomTag(room) {
		t.Fatalf("shown label %q %v", shown, err)
	}
	if id, err := e.s.ResolveRoom(ctx, room); err != nil || id != room {
		t.Fatalf("by id: %q %v", id, err)
	}
	info, err := e.s.r.Info(ctx, room)
	if err != nil || info.Label != shown {
		t.Fatalf("info label %q %v", info.Label, err)
	}
	if local, _ := e.s.roomLabel(ctx, e.s.local); local != LocalLabel {
		t.Fatalf("the local room is shown as %q", local)
	}
}

func signChainAfter(t *testing.T, a *lnode, room string, n int) [][]byte {
	t.Helper()
	out := signChainAfterOnly(t, a, room, n)
	if res, err := a.r.Receive(context.Background(), room, 0, out...); err != nil || res[len(res)-1].Disposition != "accepted" {
		t.Fatalf("chain on %s: %v %+v", a.name, err, res[len(res)-1])
	}
	return out
}

func signChainAfterOnly(t *testing.T, a *lnode, room string, n int) [][]byte {
	t.Helper()
	a.r.mu.Lock()
	rl := a.r.rooms[room]
	seq, prev := int64(0), ""
	for id, v := range rl.ents {
		if rl.state[id].State == store.LogAccepted && v.Author() == a.id && v.Fields().Seq > seq {
			seq, prev = v.Fields().Seq, id
		}
	}
	heads := acceptedHeads(rl)
	a.r.mu.Unlock()
	if prev != "" && !slices.Contains(heads, prev) {
		t.Fatalf("%s's last entry %s is not a head %v", a.name, prev, heads)
	}
	parents := heads
	var out [][]byte
	for i := 0; i < n; i++ {
		e, err := core.NewEntry(a.key, core.EntryFields{Room: room, Seq: seq + 1, Prev: prev, Parents: parents,
			Kind: core.EntryAdd, Target: fakeNode(len(a.name)<<20 + i), TargetKey: testKeys(fakeNode(len(a.name)<<20 + i)), Name: fmt.Sprintf("n%d", i), Created: *a.clock})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Wire())
		prev, seq = e.ID(), seq+1
		parents = []string{prev}
	}
	return out
}

type pollLink struct {
	joinLink
	mu     sync.Mutex
	pages  int
	before func(q wire.JoinRequest) (wire.JoinReply, bool)
}

func (l *pollLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	var q wire.JoinRequest
	_ = json.Unmarshal(body, &q)
	if l.before != nil && q.Op == wire.JoinPoll {
		if rp, ok := l.before(q); ok {
			return rp, nil
		}
	}
	rp, err := l.joinLink.Join(ctx, addrs, check, body)
	var a wire.JoinAnswer
	if err == nil && json.Unmarshal(rp.Body, &a) == nil && a.State == wire.JoinStateSigned {
		l.mu.Lock()
		l.pages++
		l.mu.Unlock()
	}
	return rp, err
}

func (l *pollLink) signedPages() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pages
}

func TestJoinOfAHeldRoomThroughAnAdminItDoesNotKnowYetAcrossPages(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(c)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	signChainAfter(t, a, room, 300)
	joinRoom(t, jn, a, c, room, RoleAdmin, false)
	b.restart()
	if slices.Contains(b.state(room).Members, c.id) {
		t.Fatal("b knows c already")
	}
	rows := b.logRows(room)
	link := &pollLink{joinLink: joinLink{jn, b}}
	var afterFirst []int
	link.before = func(q wire.JoinRequest) (wire.JoinReply, bool) {
		if q.After != 0 {
			afterFirst = append(afterFirst, b.logRows(room))
		}
		return wire.JoinReply{}, false
	}
	tok := c.invite(room, RoleMember, false)
	j := b.linkJoiner(link)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	c.confirm(c.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if len(afterFirst) == 0 || afterFirst[0] != rows {
		t.Fatalf("after page one b's log has %v rows, had %d: page one must commit nothing", afterFirst, rows)
	}
	sameState(t, "b caught up through c", c.state(room), b.state(room))
	if !b.pulled(room) {
		t.Fatal("the join through a member did not catch up")
	}
}

func TestResumedPinnedJoinFromANonMemberCannotWriteAfterJoiningAnotherWay(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, x := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "x", clock)
	m, v := newLNode(t, "m", clock), newLNode(t, "v", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(x)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, "", false)
	joinRoom(t, jn, a, x, room, "", false)
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	x.pull(room, a)
	wantNodes(t, "admins", x.state(room).Admins, a.id, b.id, x.id)
	joinRoom(t, jn, a, m, room, RoleMember, false)
	x.pull(room, a)
	a.change(room, Change{Kind: core.EntryRemove, Target: x.id})
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	x.change(room, Change{Kind: core.EntryRemove, Target: m.id})

	j := v.joiner(jn)
	tok1 := x.invite(room, RoleMember, false)
	v.preview(j, tok1)
	v.accept(j, tok1, 0)
	x.confirm(x.onlyRequest(room).ID)
	v.m.testHook = func(p string) error {
		if p == "ingest:apply" {
			return errors.New("interrupted")
		}
		return nil
	}
	_, err := j.Resume(context.Background(), time.Minute)
	v.m.testHook = nil
	if err == nil {
		t.Fatal("the interrupted join did not fail")
	}
	if _, held, _ := v.st.RoomGen(context.Background(), room); !held {
		t.Fatal("J1 did not pin the room")
	}

	jn.mu.Lock()
	jn.down[addrOf(x)] = true
	jn.mu.Unlock()
	tok2 := a.invite(room, RoleMember, false)
	v.preview(j, tok2)
	v.accept(j, tok2, 0)
	a.confirm(a.onlyRequest(room).ID)
	got := v.resume(j, time.Minute)
	signed := 0
	for _, o := range got {
		if o.State == wire.JoinStateSigned {
			signed++
		}
	}
	if signed != 1 {
		t.Fatalf("J2: %+v", got)
	}
	wantNodes(t, "v's members", v.state(room).Members, a.id, b.id, m.id, v.id)

	jn.mu.Lock()
	jn.down[addrOf(x)] = false
	jn.mu.Unlock()
	rows := v.logRows(room)
	wantOutcome(t, v.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinServerNotMember)
	wantNodes(t, "v's members after", v.state(room).Members, a.id, b.id, m.id, v.id)
	if n := v.logRows(room); n != rows {
		t.Fatalf("v's log has %d rows, had %d", n, rows)
	}
	if _, held, _ := v.st.RoomGen(context.Background(), room); !held {
		t.Fatal("the room was left")
	}
}

func legacyJoin(t *testing.T, jn *joinNet, a, b *lnode, room, label string) {
	t.Helper()
	ctx := context.Background()
	tok := mustToken(t, a.invite(room, RoleMember, false))
	var server string
	j := b.joiner(jn)
	rp, an, err := j.call(ctx, tok.Addrs, fingerprintCheck(tok, &server), wire.JoinRequest{Op: wire.JoinOpen, Invite: secretHash(tok.Secret), Proof: j.proof(tok)})
	if err != nil {
		t.Fatal(err)
	}
	p, err := answerPreview(rp, an, server)
	if err != nil {
		t.Fatal(err)
	}
	gen, _, err := b.st.RoomGen(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	h := secretHash(tok.Secret)
	if _, _, err := b.st.AddJoin(ctx, store.Join{Invite: h, Room: p.Room, Label: label, CreateID: p.Create, Role: p.Role,
		History: p.History, Member: p.Member, Admin: p.Admin, Addrs: tok.Addrs, Gen: gen, Expires: p.Expires, Created: *b.clock}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.call(ctx, tok.Addrs, func(string) error { return nil },
		wire.JoinRequest{Op: wire.JoinAccept, Invite: secretHash(tok.Secret), Proof: j.proof(tok), Terms: p.ID}); err != nil {
		t.Fatal(err)
	}
	a.confirm(a.onlyRequest(room).ID)
}

func TestPendingLegacyJoinUnderAnotherLabelIsRefusedAndTheRoomStays(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	legacyJoin(t, jn, a, b, room, "payroll")
	rows := b.logRows(room)
	b.restart()
	got := b.resume(b.joiner(jn), time.Minute)
	if len(got) != 1 || got[0].State != wire.JoinStateRefused || !strings.Contains(got[0].Reason, "held here as") {
		t.Fatalf("outcome %+v", got)
	}
	if n := b.logRows(room); n != rows {
		t.Fatalf("b's log has %d rows, had %d", n, rows)
	}
	if _, held, _ := b.st.RoomGen(context.Background(), room); !held {
		t.Fatal("the room was left")
	}
	b.pull(room, a)
	if !b.pulled(room) {
		t.Fatal("the room does not work after the refusal")
	}
}

func TestJoinPageThatDoesNotMoveOnIsRefused(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"empty", "same next"} {
		clock := lclock()
		a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
		jn := newJoinNet()
		jn.serve(a)
		room := a.create("team")
		calls := 0
		link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
			if an.State != wire.JoinStateSigned {
				return
			}
			if calls++; calls > 20 {
				return
			}
			an.More = true
			if mode == "empty" {
				an.Entries, an.Next = nil, 1<<40
			} else {
				an.Next = 0
			}
		})
		j := b.linkJoiner(link)
		tok := a.invite(room, RoleMember, false)
		b.preview(j, tok)
		b.accept(j, tok, 0)
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinBadPage)
		if calls > 3 {
			t.Fatalf("%s: %d signed pages read", mode, calls)
		}
		if _, held, _ := b.st.RoomGen(context.Background(), room); held {
			t.Fatalf("%s: the room is held after a refused join", mode)
		}
	}
}

func TestJoinPageOverTheLimitsIsRefused(t *testing.T) {
	for _, limit := range []string{"entries", "bytes"} {
		clock := lclock()
		a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
		jn := newJoinNet()
		jn.serve(a)
		room := a.create("team")
		size := func(es []json.RawMessage) int {
			n := 0
			for _, e := range es {
				n += len(e) + 1
			}
			return n
		}
		link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
			if an.State != wire.JoinStateSigned || len(an.Entries) == 0 {
				return
			}
			if limit == "entries" {
				for len(an.Entries) <= wire.MaxJoinEntries {
					an.Entries = append(an.Entries, an.Entries[len(an.Entries)-1])
				}
				return
			}
			for size(an.Entries) <= maxJoinPageBytes {
				an.Entries = append(an.Entries, an.Entries[len(an.Entries)-1])
			}
			if len(an.Entries) > wire.MaxJoinEntries {
				t.Errorf("%d entries: the bytes case must stay under the entry limit", len(an.Entries))
			}
		})
		if limit == "bytes" {
			old := maxJoinPageBytes
			maxJoinPageBytes = 4 << 10
			t.Cleanup(func() { maxJoinPageBytes = old })
		}
		j := b.linkJoiner(link)
		tok := a.invite(room, RoleMember, false)
		b.preview(j, tok)
		b.accept(j, tok, 0)
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinBadPage)
	}
}

func TestJoinOfAHeldRoomGivesUpWhenWhatItKeepsPassesTheLimit(t *testing.T) {
	t.Parallel()
	for _, limit := range []string{"entries", "bytes"} {
		clock := lclock()
		a, b, x, v := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "x", clock), newLNode(t, "v", clock)
		jn := newJoinNet()
		jn.serve(a)
		jn.serve(x)
		room := a.create("team")
		joinRoom(t, jn, a, b, room, "", false)
		joinRoom(t, jn, a, x, room, "", false)
		b.pull(room, a)
		b.confirm(b.onlyRequest(room).ID)
		a.pull(room, b)
		joinRoom(t, jn, a, v, room, RoleMember, false)
		x.pull(room, a)
		a.change(room, Change{Kind: core.EntryRemove, Target: x.id})
		b.pull(room, a)
		b.confirm(b.onlyRequest(room).ID)
		a.pull(room, b)
		v.pull(room, a)
		if slices.Contains(v.state(room).Members, x.id) {
			t.Fatal("v does not know x was removed")
		}
		tok := x.invite(room, RoleMember, false)
		link := &pollLink{joinLink: joinLink{jn, v}}
		j := v.linkJoiner(link)
		v.preview(j, tok)
		v.accept(j, tok, 0)
		x.confirm(x.onlyRequest(room).ID)
		signChainAfter(t, x, room, 700)

		if limit == "entries" {
			j.pendingLimit = 300
		} else {
			j.pendingBytes = 100 << 10
		}
		rows := v.logRows(room)
		got := v.resume(j, time.Minute)

		wantOutcome(t, got, wire.JoinStateRefused, ReasonJoinServerNotMember)
		if n := link.signedPages(); n > 2 {
			t.Fatalf("%s: %d signed pages read of 3", limit, n)
		}
		if n := v.logRows(room); n != rows {
			t.Fatalf("%s: v's log has %d rows, had %d", limit, n, rows)
		}
	}
}

func TestJoinOfAHeldRoomDoesNotChargeEntriesHeldHere(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(c)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	signChainAfter(t, a, room, 300)
	b.pull(room, a)
	joinRoom(t, jn, a, c, room, RoleAdmin, false)
	link := &pollLink{joinLink: joinLink{jn, b}}
	failed := false
	link.before = func(q wire.JoinRequest) (wire.JoinReply, bool) {
		if q.After != 0 && !failed {
			failed = true
			return wire.JoinReply{Status: 503, RetryAfter: time.Second}, true
		}
		return wire.JoinReply{}, false
	}
	tok := c.invite(room, RoleMember, false)
	j := b.linkJoiner(link)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	c.confirm(c.onlyRequest(room).ID)

	j.pendingLimit = 100
	got := b.resume(j, time.Minute)

	wantOutcome(t, got, wire.JoinStateSigned, "")
	if !failed {
		t.Fatal("no poll failed")
	}
	sameState(t, "b caught up through c", c.state(room), b.state(room))
}

func TestLegacyRoomLabelledLocalIsShownWithItsIdEverywhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	net := newMemNet()
	y := newPNode(t, net, "y", newLNode(t, "y", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, y.lnode)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "bob", "/work/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Levels(ctx, ag.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	y.register("yan")
	y.send(room, "yan", "from the other machine")
	b.mustPull(room, y, PullOpts{})
	shown := s.r.ShownLabel(room, LocalLabel)
	if shown != LocalLabel+"#"+roomTag(room) {
		t.Fatalf("shown %q", shown)
	}

	u, err := s.Unread(ctx, ag.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rc := range u.Rooms {
		if rc.Room == room {
			found = true
			if rc.Label != shown {
				t.Fatalf("unread labels the room %q", rc.Label)
			}
		} else if rc.Room != s.local && rc.Label == LocalLabel {
			t.Fatalf("unread: %+v", rc)
		}
	}
	if !found || len(u.First) == 0 {
		t.Fatalf("no unread mail from the room: %+v", u)
	}
	ls, err := s.Levels(ctx, ag.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.Room != s.local && display.LabelKey(l.Label) == LocalLabel {
			t.Fatalf("levels: %+v", ls)
		}
	}

	y.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	b.mustPull(room, y, PullOpts{})
	q := b.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(77), Name: "zed"})
	v, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if v.RoomLabel != shown || !strings.Contains(v.Text, room) {
		t.Fatalf("describe: %q %q", v.RoomLabel, v.Text)
	}
	as, err := s.r.Alerts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(as, func(a Alert) bool { return a.ID == q.ID }); i < 0 || as[i].Text != v.Text {
		t.Fatalf("alerts %+v, describe %q", as, v.Text)
	}
	if c, err := s.Confirm(ctx, q.ID, true, true, "", v.Text); err != nil || c.State != store.RequestApproved {
		t.Fatalf("approve the text shown: %+v %v", c, err)
	}

	jn := newJoinNet()
	jn.serve(y.lnode)
	_, err = b.joiner(jn).JoinPreview(ctx, y.invite(room, RoleMember, false))
	if err == nil || !strings.Contains(err.Error(), "reads as local") {
		t.Fatalf("preview of the held room: %v", err)
	}
}

func TestARoomLabelledLocalFromElsewhereIsShownOneWayEverywhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	net := newMemNet()
	y := newPNode(t, net, "y", newLNode(t, "y", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, y.lnode)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "bob", "/work/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Levels(ctx, ag.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	y.register("yan")
	y.send(room, "yan", "from the other machine")
	b.mustPull(room, y, PullOpts{})

	want := LocalLabel + "#" + roomTag(room)
	rs, err := s.RoomList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		switch {
		case r.ID == room && r.Label != want:
			t.Fatalf("room list labels the room %q, want %q", r.Label, want)
		case r.ID != s.local && display.LabelKey(r.Label) == LocalLabel:
			t.Fatalf("room list shows %s as local", r.ID)
		}
	}
	v, err := s.Inbox(ctx, ag.ID, want, InboxOpts{Limit: 10})
	if err != nil {
		t.Fatalf("the label shown does not name the room: %v", err)
	}
	if len(v.Entries) == 0 {
		t.Fatal("no entries")
	}
	for _, e := range v.Entries {
		if e.Room != room || e.RoomLabel != want {
			t.Fatalf("entry in %s labelled %q", e.Room, e.RoomLabel)
		}
	}
	if id, err := s.ResolveRoom(ctx, LocalLabel); err != nil || id != s.local {
		t.Fatalf("local resolves to %s, %v", id, err)
	}
	if got := s.r.ShownLabel(room, LocalLabel); got != want {
		t.Fatalf("ShownLabel %q", got)
	}
	y.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	b.mustPull(room, y, PullOpts{})
	q := b.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(78), Name: "zed"})
	d, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if d.RoomLabel != want || !strings.Contains(d.Text, want) {
		t.Fatalf("describe: %q %q", d.RoomLabel, d.Text)
	}
}
