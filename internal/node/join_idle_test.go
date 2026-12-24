package node

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestIdleResumeLeavesDroppedAddressesOut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	net := newJoinNet()
	net.serve(a)
	s := &Surface{m: b.m, j: b.joiner(net), book: addrbook.NewBook(), net: Network{State: NetworkOn}}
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
	if o, err := s.JoinAccept(ctx, token, previewOf(s.j, token), 0); err != nil || o.State != wire.JoinStateAccepted {
		t.Fatalf("accept: %+v %v", o, err)
	}
	exchange := &Exchange{r: b.r, book: s.book}
	exchange.keepBook()
	wantOutcome(t, resume(), wire.JoinStateAccepted, "")
	if s.book.CanDial(a.id) {
		t.Fatal("pending poll restored a nonmember")
	}

	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, resume(), wire.JoinStateSigned, "")
	exchange.keepBook()
	if !s.book.CanDial(a.id) {
		t.Fatal("approval did not restore the admin address")
	}
	s.book.Keep(func(n string) bool { return n != a.id })
	if s.book.CanDial(a.id) {
		t.Fatal("failed address still present")
	}
	if got := resume(); len(got) != 0 || s.book.CanDial(a.id) {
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
	if !s.book.CanDial(c.id) || s.book.CanDial(a.id) {
		t.Fatal("accept must learn only its own admin")
	}
	c.confirm(c.onlyRequest(other).ID)
	wantOutcome(t, resume(), wire.JoinStateSigned, "")
	if !s.book.CanDial(c.id) || s.book.CanDial(a.id) {
		t.Fatal("admission must learn only its own admin")
	}
	if err := s.SeedBook(ctx); err != nil || !s.book.CanDial(a.id) {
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
			s := &Surface{m: m, j: NewJoiner(&Rooms{m: m}, nil, JoinerOpts{}), book: addrbook.NewBook(), net: Network{State: NetworkOn}}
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
