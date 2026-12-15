package node

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Requirements: T3
func TestIdleResumeLeavesDroppedAddressesOut(t *testing.T) {
	ctx := t.Context()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	net := newJoinNet()
	net.serve(a)
	s := &Surface{m: b.m, j: b.joiner(net), book: NewAddrBook(), net: Network{State: NetworkOn}}
	resume := func() []JoinOutcome {
		t.Helper()
		got, err := s.ResumeJoins(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := resume(); len(got) != 0 {
		t.Fatal(got)
	}
	room := a.create("team")
	token := a.invite(room, RoleMember, false)
	b.preview(s.j, token)
	if o, err := s.JoinAccept(ctx, token, previewOf(s.j, token), 0); err != nil || o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v %v", o, err)
	}
	exchange := &Exchange{r: b.r, book: s.book}
	exchange.keepBook() // the scheduler has not seen membership yet
	wantOutcome(t, resume(), JoinStateAccepted, "")
	if s.book.canDial(a.id) {
		t.Fatal("pending poll restored a nonmember")
	}

	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, resume(), JoinStateSigned, "")
	exchange.keepBook()
	if !s.book.canDial(a.id) {
		t.Fatal("approval did not restore the admin address")
	}
	for i := 0; i < addrDropFails; i++ {
		s.book.Failed(a.id, addrOf(a), clock.Add(time.Duration(i)*addrDropAfter))
	}
	if s.book.canDial(a.id) {
		t.Fatal("failed address still present")
	}
	if got := resume(); len(got) != 0 || s.book.canDial(a.id) {
		t.Fatalf("idle poll restored a dropped address: %v %+v", s.book.Addrs(a.id), got)
	}
	c := newLNode(t, "c", clock)
	net.serve(c)
	other := c.create("other")
	token = c.invite(other, RoleMember, false)
	b.preview(s.j, token)
	if _, err := s.JoinAccept(ctx, token, previewOf(s.j, token), 0); err != nil {
		t.Fatal(err)
	}
	if !s.book.canDial(c.id) || s.book.canDial(a.id) {
		t.Fatal("accept must learn only its own admin")
	}
	c.confirm(c.onlyRequest(other).ID)
	wantOutcome(t, resume(), JoinStateSigned, "")
	if !s.book.canDial(c.id) || s.book.canDial(a.id) {
		t.Fatal("admission must learn only its own admin")
	}
	if err := s.SeedBook(ctx); err != nil || !s.book.canDial(a.id) {
		t.Fatalf("startup did not reload recorded joins: %v", err)
	}
}

func BenchmarkIdleJoinResume(b *testing.B) {
	for _, n := range []int{0, 256} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			st, err := store.Open(filepath.Join(b.TempDir(), "test.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer st.Close()
			ctx := b.Context()
			for i := 0; i < n; i++ {
				j := store.Join{Invite: fmt.Sprintf("%096x", i), Admin: "admin", Addrs: []string{"admin.test:7443"}, Created: time.Now()}
				if _, _, err := st.AddJoin(ctx, j); err != nil {
					b.Fatal(err)
				}
				if err := st.EndJoin(ctx, j.Invite, store.JoinSigned, "", j.Created); err != nil {
					b.Fatal(err)
				}
			}
			m := &Machine{st: st}
			s := &Surface{m: m, j: NewJoiner(&Rooms{m: m}, nil, JoinerOpts{}), book: NewAddrBook(), net: Network{State: NetworkOn}}
			if err := s.SeedBook(ctx); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.ResumeJoins(ctx, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
