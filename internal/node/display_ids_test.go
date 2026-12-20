package node

import (
	"fmt"
	"hash/fnv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func TestDisplayIDsFollowPublishedMembership(t *testing.T) {
	t.Parallel()
	other, self, s, room, _ := twinRoom(t)
	ctx := t.Context()
	list := []store.LogRoom{{ID: s.local}}
	x, held := s.r.displayIDs(list, nil)
	if len(held) != 1 || held[0].ID != s.local || !x.shared[self.id] || !x.shared[other.id] {
		t.Fatalf("older list: %v, shared %v", held, x.shared)
	}

	third := short(self.id) + strings.Repeat("0", len(self.id)-8)
	extra := []string{third, "keep"}
	all, err := s.ids(ctx, extra[:1])
	if err != nil || len(all.shared) != 3 || !all.shared[third] || extra[1] != "keep" {
		t.Fatalf("former writer: %v, %v, input %v", all.shared, err, extra)
	}
	cached, err := s.SharedIDs(ctx)
	if err != nil || len(cached) != 2 || cached[third] || !cached[self.id] || !cached[other.id] {
		t.Fatalf("after extra lookup: %v, %v", cached, err)
	}
	delete(cached, other.id)
	again, err := s.SharedIDs(ctx)
	if err != nil || !again[other.id] {
		t.Fatalf("caller mutation polluted cache: %v, %v", again, err)
	}
	if err := s.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if now, err := s.SharedIDs(ctx); err != nil || now != nil || !x.shared[other.id] {
		t.Fatalf("after leave: %v, %v, previous result %v", now, err, x.shared)
	}
	list = append(list, store.LogRoom{ID: room})
	after, held := s.r.displayIDs(list, []string{other.id})
	if len(held) != 1 || held[0].ID != s.local || !after.shared[self.id] || !after.shared[other.id] {
		t.Fatalf("former correspondent: %v, shared %v", held, after.shared)
	}
}

func TestRouteLabelMatchesFNV32a(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "a", "alice", "claude-a2p2", "human", strings.Repeat("agent-01_", 12)} {
		h := fnv.New32a()
		_, _ = h.Write([]byte(s))
		if got, want := routeLabel(s), h.Sum32(); got != want {
			t.Fatalf("routeLabel(%q) = %#x, want %#x", s, got, want)
		}
	}
}

func BenchmarkDisplayIDs(b *testing.B) {
	for _, n := range []int{1, 32, 256} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			e := newSurf(b)
			st := &members.State{Members: []string{e.s.m.ID}}
			for i := 1; i < n; i++ {
				st.Members = append(st.Members, fmt.Sprintf("%08x%056x", i, i))
			}
			e.s.r.setState(e.s.local, st)
			b.ReportAllocs()
			for b.Loop() {
				if got, err := e.s.SharedIDs(b.Context()); err != nil || got != nil {
					b.Fatalf("unexpected shared IDs: %v, %v", got, err)
				}
			}
		})
	}
}
