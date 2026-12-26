package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestTheThreeNotMemberRefusalsAreTheSameBytes(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	c := newLNode(t, "c", a.clock)
	ctx := context.Background()
	q := func(room string) *wire.PullRequest {
		heads, _ := a.r.rooms[room].logHeads()
		return &wire.PullRequest{V: wire.PullVersion, Room: room, Sum: wire.Sum(nil), Log: wire.PullLog{Heads: heads}}
	}
	body := func(peer string, q *wire.PullRequest) string {
		_, err := a.x.Serve(ctx, peer, q)
		var pe *wire.PullError
		if !errors.As(err, &pe) || pe.Status != 403 {
			t.Fatalf("not refused: %v", err)
		}
		raw, _ := json.Marshal(pe)
		return string(raw)
	}
	unknown := q(room)
	unknown.Room = "r_" + strings.Repeat("e", 32)
	bodies := []string{body(b.id, unknown), body(c.id, q(room))}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	bodies = append(bodies, body(b.id, q(room)))
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Fatalf("bodies differ: %q", bodies)
	}
}

func TestEveryNotMemberRefusalForgetsTheLogAndMutesEntriesAndOffers(t *testing.T) {
	a, b, net, room := pairWithHistory(t)
	for i := 0; i < 24; i++ {
		a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(10 + i), Name: fmt.Sprintf("j%d", i), History: true})
	}
	b.mustPull(room, a, PullOpts{})
	a.mustPull(room, b, PullOpts{})
	b.send(room, "bob", "a backlog")
	a.send(room, "alice", "x")
	removed := false
	net.lose = func(_, _ string, q *wire.PullRequest, _ *wire.PullResponse) bool {
		if q.Sum != "" && !removed {
			removed = true
			a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
		}
		return false
	}
	if _, err := b.pullFrom(room, a, PullOpts{Offer: true}); !isNotMember(err) {
		t.Fatalf("continuation: %v", err)
	}
	if obs, _ := observedOf(t, b, room, a.id); obs != nil {
		t.Fatalf("the observed log survived a refusal: %+v", obs)
	}
	net.lose = nil
	var accepted int
	for _, e := range b.r.rooms[room].mach.Offer() {
		if b.r.rooms[room].state[e.ID()].State == store.LogAccepted {
			accepted++
		}
	}
	whole := 0
	for _, e := range b.r.rooms[room].mach.Offer() {
		whole += len(e.Wire()) + 1
	}
	defer func(v int) { maxRequestBytes = v }(maxRequestBytes)
	maxRequestBytes = whole + 3*wireMargin
	n0 := len(net.heard)
	if _, err := b.pullFrom(room, a, PullOpts{Offer: true}); !isNotMember(err) {
		t.Fatalf("resend: %v", err)
	}
	if q := net.heard[n0]; len(q.Log.Entries) != accepted || q.Offer != nil {
		t.Fatalf("resend: %d of %d entries, %d offered", len(q.Log.Entries), accepted, len(q.Offer))
	}
	for i := 0; i < 2; i++ {
		n0 = len(net.heard)
		if _, err := b.pullFrom(room, a, PullOpts{Offer: true}); !isNotMember(err) {
			t.Fatalf("muted: %v", err)
		}
		if q := net.heard[n0]; q.Log.Entries != nil || q.Offer != nil {
			t.Fatalf("muted: %d entries, %d offered", len(q.Log.Entries), len(q.Offer))
		}
	}
}
