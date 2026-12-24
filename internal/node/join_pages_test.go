package node

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
)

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
