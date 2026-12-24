package node

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func signChain(t *testing.T, a *lnode, room string, n int) [][]byte {
	t.Helper()
	rl := a.r.rooms[room]
	prev, seq := rl.createID, int64(1)
	var out [][]byte
	for i := 0; i < n; i++ {
		target := fakeNode(i + 1)
		e, err := core.NewEntry(a.key, core.EntryFields{Room: room, Seq: seq + 1, Prev: prev,
			Parents: []string{prev}, Kind: core.EntryAdd, Target: target, TargetKey: testKeys(target), Name: fmt.Sprintf("m%d", i), Created: *a.clock})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Wire())
		prev, seq = e.ID(), seq+1
	}
	return out
}

func TestJoinPollPagesALogLongerThan256Entries(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	ws := signChain(t, a, room, 300)
	if res, err := a.r.Receive(context.Background(), room, 0, ws...); err != nil || res[len(res)-1].Disposition != "accepted" {
		t.Fatalf("chain: %v %+v", err, res[len(res)-1])
	}
	joinRoom(t, jn, a, b, room, RoleMember, false)
	var pages []int64
	for _, q := range jn.heard {
		if q.Op == wire.JoinPoll {
			pages = append(pages, q.After)
		}
	}

	if !slices.Equal(pages[len(pages)-2:], []int64{0, 256}) {
		t.Fatalf("poll offsets: %v", pages)
	}
	wa, _ := a.r.Offer(room)
	wb, _ := b.r.Offer(room)
	if len(wa) != 302 || len(wb) != len(wa) {
		t.Fatalf("logs: a %d, b %d", len(wa), len(wb))
	}
	sameState(t, "a and b", a.state(room), b.state(room))
}

func TestJoinerRemovedLaterIsToldRemoved(t *testing.T) {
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
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRemoved, wire.CodeRemoved)
	if b.r.rooms[room] != nil {
		t.Fatal("a removed joiner pinned the room")
	}
}

func TestJoinWrongServerKeyStopsTheJoinerBeforeTheSecretLeaves(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, m := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "m", clock)
	jn := newJoinNet()
	jn.serveAt(addrOf(a), m)
	room := a.create("team")
	tok := a.invite(room, "", false)
	_, err := b.joiner(jn).JoinPreview(context.Background(), tok)
	if !errors.Is(err, ErrWrongKey) {
		t.Fatalf("got %v, want wrong_key", err)
	}
	if jn.bodies[addrOf(a)] != 0 || len(jn.heard) != 0 {
		t.Fatalf("the server saw %d bodies", jn.bodies[addrOf(a)])
	}
	if strings.Contains(err.Error(), mustToken(t, tok).SecretText()[:10]) {
		t.Fatal("the error carries the secret")
	}
}

func TestJoinRestartOfEitherSideInEveryStateResumes(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, "", true)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.restart()
	j = b.joiner(jn)
	if _, err := j.JoinAccept(context.Background(), tok, previewOf(j, tok), 0); err == nil {
		t.Fatal("accepted without a preview in this run")
	}
	b.preview(j, tok)
	a.restart()
	if p := b.preview(j, tok); p.State != wire.JoinStatePreviewed || p.Role != RoleAdmin {
		t.Fatalf("preview after the admin restarted: %+v", p)
	}
	b.accept(j, tok, 0)
	a.restart()
	b.restart()
	j = b.joiner(jn)
	wantOutcome(t, b.resume(j, 0), wire.JoinStateAccepted, "")
	q := a.onlyRequest(room)
	if q.Kind != "admin" || q.Action != ActionAdmitAdmin {
		t.Fatalf("request for the second machine: %+v", q)
	}
	a.confirm(q.ID)
	a.restart()
	b.restart()
	j = b.joiner(jn)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	sameState(t, "after join", a.state(room), b.state(room))
	wantNodes(t, "admins", b.state(room).Admins, a.id, b.id)
	b.restart()
	if os := b.resume(b.joiner(jn), time.Minute); len(os) != 0 {
		t.Fatalf("a finished join resumed: %+v", os)
	}
	sameState(t, "after b restarts", a.state(room), b.state(room))
}

func TestJoinAgainAfterLeavingLocallySignsNoNewGrant(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	if err := b.r.Leave(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	signs := a.r.signs
	tok := a.invite(room, RoleAdmin, true)
	j := b.joiner(jn)
	if p := b.preview(j, tok); p.Role != RoleMember {
		t.Fatalf("a member's preview shows the role it has: %+v", p)
	}
	b.accept(j, tok, 0)
	q := a.onlyRequest(room)
	if q.Action != ActionRejoin || q.Node != b.id {
		t.Fatalf("request: %+v", q)
	}
	if c := a.confirm(q.ID); len(c.Entries) != 0 || c.Reason != ReasonNoGrant {
		t.Fatalf("confirmation: %+v", c)
	}
	if a.r.signs != signs {
		t.Fatal("a grant was signed for a machine that is still a member")
	}
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	sameState(t, "after joining again", a.state(room), b.state(room))
}

func TestJoinRestoredMachineThatKnowsNoCurrentMemberCatchesUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	jn := newJoinNet()
	jn.serve(a)
	jn.serve(c)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, "", false)
	snap := filepath.Join(t.TempDir(), "b-copy.db")
	b.st.Close()
	copyDB(t, b.path, snap)
	b.open()

	joinRoom(t, jn, a, c, room, "", false)
	b.pull(room, a)
	b.confirm(b.onlyRequest(room).ID)
	a.pull(room, b)
	c.pull(room, b)
	wantNodes(t, "admins", c.state(room).Admins, a.id, b.id, c.id)
	b.change(room, Change{Kind: core.EntryRemove, Target: a.id})
	c.pull(room, b)
	c.confirm(c.onlyRequest(room).ID)
	wantNodes(t, "members now", c.state(room).Members, b.id, c.id)

	b.st.Close()
	copyDB(t, snap, b.path)
	b.open()
	wantNodes(t, "the restored copy's members", b.state(room).Members, a.id, b.id)
	tok := c.invite(room, "", false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	if q := c.onlyRequest(room); q.Action != ActionRejoin || q.Node != b.id {
		t.Fatalf("request on c: %+v", q)
	}
	signs := c.r.signs
	c.confirm(c.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if c.r.signs != signs {
		t.Fatal("a grant was signed for a machine that is still a member")
	}
	sameState(t, "restored b caught up", c.state(room), b.state(room))
}
