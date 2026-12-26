package peer

import (
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type inH struct {
	dbH
	r *node.Reacher
}

func (h inH) Inbound(from, local string) { h.r.ConnectedIn(from, local) }

func TestOverTLSAMemberConnectingInMakesTheListenerReachableAndANonMemberDoesNot(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b)
	r := node.NewReacher(a.cl, node.ReachOpts{Members: a.r.OtherMembers, Addrs: func() []string { return nil }})
	addr := serve(t, a.id, inH{dbH{a.h, node.NewDialBackServer(a.r, NewProber(a.id))}, r}, nil)

	x := newPM(t, "x", false)
	x.book.Replace(a.node(), []string{addr}, time.Now())
	if _, err := x.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err == nil {
		t.Fatal("a non-member was answered")
	}
	if got := r.Get(); got.State == node.ReachYes || len(got.ConnectedIn) != 0 {
		t.Fatalf("a non-member's handshake counted: %+v", got)
	}

	b.book.Keep(func(n string) bool { return n != a.node() })
	b.book.Replace(a.node(), []string{addr}, time.Now())
	if _, err := b.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	got := r.Get()
	if got.State != node.ReachYes || len(got.ConnectedIn) != 1 || got.ConnectedIn[0].Node != b.node() ||
		got.ConnectedIn[0].Local != addr {
		t.Fatalf("after a member connected in: %+v", got)
	}
}

type inRec struct {
	dbH
	r    *node.Rooms
	mu   sync.Mutex
	keys map[string]int
}

func (h *inRec) SharesRoom(n string) bool { return h.r.SharesRoom(n) }

func (h *inRec) Inbound(from, _ string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys[from]++
}

func (h *inRec) count(n string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.keys[n]
}

func TestOverTLSAStrangersRequestIsNotRecordedAsConnectedIn(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	group(t, a, b)
	h := &inRec{dbH: dbH{a.h, node.NewDialBackServer(a.r, NewProber(a.id))}, r: a.r, keys: map[string]int{}}
	addr := serve(t, a.id, h, nil)
	for i := range 3 {
		x := newPM(t, "x", false)
		x.book.Replace(a.node(), []string{addr}, time.Now())
		if _, err := x.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err == nil {
			t.Fatalf("stranger %d was answered", i)
		}
		if n := h.count(x.node()); n != 0 {
			t.Fatalf("stranger %d recorded as connected in %d times", i, n)
		}
	}
	forget(b.book, a.node())
	b.book.Replace(a.node(), []string{addr}, time.Now())
	if _, err := b.cl.DialBack(bg, a.node(), []string{"127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	if h.count(b.node()) == 0 {
		t.Fatal("a member's request was not recorded")
	}
}
