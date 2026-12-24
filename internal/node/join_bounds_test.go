package node

import (
	"context"
	"encoding/json"
	"fmt"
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

func createWire(a *lnode, room string) json.RawMessage {
	a.r.mu.Lock()
	defer a.r.mu.Unlock()
	rl := a.r.rooms[room]
	return json.RawMessage(rl.ents[rl.createID].Wire())
}

func lower[T any](t *testing.T, v *T, x T) {
	old := *v
	*v = x
	t.Cleanup(func() { *v = old })
}

func countHook(t *testing.T, machine *Machine, p string) func() int {
	var mu sync.Mutex
	n := 0
	machine.testHook = func(at string) error {
		if at == p {
			mu.Lock()
			n++
			mu.Unlock()
		}
		return nil
	}
	t.Cleanup(func() { machine.testHook = nil })
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

var pagingMost = map[string]int{"pages": 21, "bytes": 32, "stall": 6, "time": 7}

func TestJoinAnswerThatPagesWithoutEndIsRefusedWithinTheBoundsOfOneJoin(t *testing.T) {
	for _, mode := range []string{"pages", "bytes", "stall", "time"} {
		t.Run(mode, func(t *testing.T) {
			clock := lclock()
			a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
			jn := newJoinNet()
			jn.serve(a)
			room := a.create("team")
			create := createWire(a, room)
			switch mode {
			case "pages":
				lower(t, &maxJoinPages, 20)
			case "bytes":
				lower(t, &maxJoinBytes, 16<<10)
			case "time":
				lower(t, &joinStallMax, time.Hour)
				lower(t, &joinPagingMax, 5*time.Minute)
			}
			pages, next := 0, int64(0)
			link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
				if an.State != wire.JoinStateSigned {
					return
				}
				if pages++; pages > 300 {
					return
				}
				if mode == "stall" || mode == "time" {
					*clock = clock.Add(time.Minute)
				}
				if pages == 1 {
					an.More, an.Heads, next = true, nil, an.Next
					return
				}
				next++
				an.Entries, an.More, an.Next, an.Heads = []json.RawMessage{create}, true, next, nil
			})
			j := b.linkJoiner(link)
			tok := a.invite(room, RoleMember, false)
			b.preview(j, tok)
			b.accept(j, tok, 0)
			a.confirm(a.onlyRequest(room).ID)
			wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateRefused, ReasonJoinTooLong)
			if pages > pagingMost[mode] {
				t.Fatalf("%d signed pages read", pages)
			}
			if _, held, _ := b.st.RoomGen(context.Background(), room); held {
				t.Fatal("the room is held after a refused join")
			}
		})
	}
}

func TestJoinOfALongLogOverASlowLinkIsSignedWithinTheBounds(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	signChainAfter(t, a, room, 700)
	pages := 0
	link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
		if an.State == wire.JoinStateSigned {
			pages++
			*clock = clock.Add(time.Minute + 30*time.Second)
		}
	})
	j := b.linkJoiner(link)
	tok := a.invite(room, RoleMember, false)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if pages < 3 {
		t.Fatalf("%d signed pages: the log should take three", pages)
	}
	sameState(t, "b joined", a.state(room), b.state(room))
	if !b.pulled(room) {
		t.Fatal("the join did not catch up")
	}
}

func heldRoomThroughRemovedAdmin(t *testing.T, n int) (a, v, x *lnode, jn *joinNet, room string, chain [][]byte) {
	clock := lclock()
	a, b, x, v := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "x", clock), newLNode(t, "v", clock)
	jn = newJoinNet()
	jn.serve(a)
	jn.serve(x)
	room = a.create("team")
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

	chain = signChainAfterOnly(t, x, room, n)
	return a, v, x, jn, room, chain
}

func TestJoinThatPagesOneEntryAtATimeFromANonMemberDoesNotCheckEverythingKeptEachPage(t *testing.T) {
	for _, mode := range []string{"new", "held"} {
		t.Run(mode, func(t *testing.T) {
			n := map[string]int{"new": 100, "held": 10}[mode]
			_, v, x, jn, room, chain := heldRoomThroughRemovedAdmin(t, n)
			held := createWire(x, room)
			lower(t, &maxJoinPages, map[string]int{"new": 600, "held": 30}[mode])
			k := 0
			link := newRewriteLink(jn, v, func(an *wire.JoinAnswer) {
				if an.State != wire.JoinStateSigned {
					return
				}
				k++
				an.Heads = nil
				switch {
				case k > len(chain)+50:
					an.Entries, an.More = nil, false
				case mode == "held" && k > 10:
					an.Entries, an.More, an.Next = []json.RawMessage{held}, true, int64(k)
				case k <= len(chain):
					an.Entries, an.More, an.Next = []json.RawMessage{chain[k-1]}, true, int64(k)
				default:
					an.Entries, an.More = nil, false
				}
			})
			j := v.linkJoiner(link)
			tok := x.invite(room, RoleMember, false)
			v.preview(j, tok)
			v.accept(j, tok, 0)
			x.confirm(x.onlyRequest(room).ID)
			rows := v.logRows(room)
			tries := countHook(t, v.m, "join:receive")
			got := v.resume(j, time.Minute)
			want := map[string]string{"new": ReasonJoinServerNotMember, "held": ReasonJoinTooLong}[mode]
			wantOutcome(t, got, wire.JoinStateRefused, want)
			if n := tries(); n > len(chain)/joinTryAgain+3 {
				t.Fatalf("what the join kept was given to the rooms %d times in %d pages", n, k)
			}
			if n := v.logRows(room); n != rows {
				t.Fatalf("v's log has %d rows, had %d", n, rows)
			}
		})
	}
}

func TestJoinWhoseHeadsAreOlderEntriesDoesNotCountAsCaughtUp(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	a.change(room, Change{Kind: core.EntryAdd, Target: fakeNode(5), Name: "later"})
	b.restart()
	a.r.mu.Lock()
	rl := a.r.rooms[room]
	createID := rl.createID
	a.r.mu.Unlock()

	stale := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
		if len(an.Heads) > 0 {
			an.Heads = []string{createID}
		}
	})
	j := b.linkJoiner(stale)
	tok := a.invite(room, RoleMember, false)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, time.Minute), wire.JoinStateSigned, "")
	if b.pulled(room) {
		t.Fatal("an answer whose heads are older entries opened the not_caught_up gate")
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

func TestPendingApprovalTextOfALegacyLocalRoomDoesNotChangeWhenAnotherRoomArrives(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	net := newMemNet()
	y := newPNode(t, net, "y", newLNode(t, "y", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	y.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	b.pin(room, y.lnode)
	b.mustPull(room, y, PullOpts{})
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	q := b.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(79), Name: "zed"})
	before, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	want := LocalLabel + "#" + roomTag(room)
	if before.RoomLabel != want {
		t.Fatalf("shown %q, want %q", before.RoomLabel, want)
	}

	other := y.create(want)
	b.pin(other, y.lnode)
	after, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if after.Text != before.Text || after.RoomLabel != want {
		t.Fatalf("the request's text changed when another room arrived:\n%q\n%q", before.Text, after.Text)
	}
	if c, err := s.Confirm(ctx, q.ID, true, true, "", before.Text); err != nil || c.State != store.RequestApproved {
		t.Fatalf("approve the text shown before the other room came: %+v %v", c, err)
	}
}

func TestRefusedLegacyJoinNamesARoomLabelledLocalAsItIsShown(t *testing.T) {
	t.Parallel()
	clock := lclock()
	y, b := newLNode(t, "y", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(y)
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee"})
	b.pin(room, y)
	b.pull(room, y)
	legacyJoin(t, jn, y, b, room, "payroll")
	got := b.resume(b.joiner(jn), time.Minute)
	if len(got) != 1 || got[0].State != wire.JoinStateRefused || !strings.Contains(got[0].Reason, "held here as") {
		t.Fatalf("outcome %+v", got)
	}
	if !strings.Contains(got[0].Reason, display.Isolate(LocalLabel+"#"+roomTag(room))) {
		t.Fatalf("the reason names the room %q", got[0].Reason)
	}
}

type cutLink struct {
	wire.JoinTransport
	mu    sync.Mutex
	polls int
	cut   func(poll int) bool
}

func (l *cutLink) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	var q wire.JoinRequest
	if json.Unmarshal(body, &q) == nil && q.Op == wire.JoinPoll {
		l.mu.Lock()
		l.polls++
		n := l.polls
		l.mu.Unlock()
		if l.cut(n) {
			return wire.JoinReply{}, fmt.Errorf("the link dropped")
		}
	}
	return l.JoinTransport.Join(ctx, addrs, check, body)
}

func TestJoinAnswerThatPagesWithoutEndIsRefusedAcrossResumes(t *testing.T) {
	for _, mode := range []string{"pages", "bytes", "stall", "time"} {
		t.Run(mode, func(t *testing.T) {
			clock := lclock()
			a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
			jn := newJoinNet()
			jn.serve(a)
			room := a.create("team")
			create := createWire(a, room)
			switch mode {
			case "pages":
				lower(t, &maxJoinPages, 20)
			case "bytes":
				lower(t, &maxJoinBytes, 16<<10)
			case "time":
				lower(t, &joinStallMax, time.Hour)
				lower(t, &joinPagingMax, 5*time.Minute)
			}
			pages, next := 0, int64(0)
			link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
				if an.State != wire.JoinStateSigned {
					return
				}
				pages++
				if mode == "stall" || mode == "time" {
					*clock = clock.Add(time.Minute)
				}
				if pages == 1 {
					an.More, an.Heads, next = true, nil, an.Next
					return
				}
				next++
				an.Entries, an.More, an.Next, an.Heads = []json.RawMessage{create}, true, next, nil
			})
			confirmed := false
			cut := &cutLink{JoinTransport: link, cut: func(n int) bool { return confirmed && n%4 == 0 }}
			j := b.linkJoiner(cut)
			tok := a.invite(room, RoleMember, false)
			b.preview(j, tok)
			b.accept(j, tok, 0)
			a.confirm(a.onlyRequest(room).ID)
			confirmed = true
			var got []JoinOutcome
			for range 100 {
				if got = b.resume(j, 0); len(got) != 1 || got[0].State != wire.JoinStateAccepted {
					break
				}
			}
			wantOutcome(t, got, wire.JoinStateRefused, ReasonJoinTooLong)
			if pages > pagingMost[mode] {
				t.Fatalf("%d signed pages read", pages)
			}

			if len(j.runs) != 0 {
				t.Fatalf("the paging of an ended join stays: %d", len(j.runs))
			}
		})
	}
}

func TestJoinOfALongLogOverALinkThatDropsOnceThenReadsSlowlyIsSigned(t *testing.T) {
	for _, mode := range []string{"resume", "restart"} {
		t.Run(mode, func(t *testing.T) {
			clock := lclock()
			a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
			jn := newJoinNet()
			jn.serve(a)
			lower(t, &maxJoinPageBytes, 760000)
			room := a.create("team")
			signChainAfter(t, a, room, 150)
			pages := 0
			link := newRewriteLink(jn, b, func(an *wire.JoinAnswer) {
				if an.State == wire.JoinStateSigned {
					pages++
					*clock = clock.Add(150 * time.Second)
				}
			})
			confirmed, dropped := false, false
			cut := &cutLink{JoinTransport: link, cut: func(int) bool {
				if confirmed && !dropped && pages == 2 {
					dropped = true
					return true
				}
				return false
			}}
			j := b.linkJoiner(cut)
			tok := a.invite(room, RoleMember, false)
			b.preview(j, tok)
			b.accept(j, tok, 0)
			a.confirm(a.onlyRequest(room).ID)
			confirmed = true
			wantOutcome(t, b.resume(j, 0), wire.JoinStateAccepted, "")
			if !dropped {
				t.Fatal("the link did not drop")
			}
			if mode == "restart" {
				j = b.linkJoiner(cut)
			}
			wantOutcome(t, b.resume(j, 0), wire.JoinStateSigned, "")
			if want := map[string]int{"resume": 3, "restart": 5}[mode]; pages != want {
				t.Fatalf("%d signed pages read, want %d", pages, want)
			}
			sameState(t, "b joined", a.state(room), b.state(room))
		})
	}
}
