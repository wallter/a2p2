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
