package node

import (
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAMemberThatJoinsAgainDialsTheNewAddressOfTheAdminAndNobodyIsAsked(t *testing.T) {
	t.Parallel()
	const old, moved = "a.test:7443", "a-moved.test:9000"
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	surface := func() *Surface {
		t.Helper()
		book, err := addrbook.LoadBook(t.Context(), b.st)
		if err != nil {
			t.Fatal(err)
		}
		s := &Surface{m: b.m, r: b.r, j: b.joiner(jn), book: book, net: Network{State: NetworkOutbound}}
		if err := s.SeedBook(t.Context()); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := surface()
	if got := s.book.Addrs(a.id); !slices.Equal(got, []string{old}) {
		t.Fatalf("before the move: %v", got)
	}
	delete(jn.at, old)
	jn.serveAt(moved, a)
	for range 2 {
		s.book.Failed(a.id, old, *clock)
	}

	signs := a.r.signs
	inv, err := a.r.Invite(t.Context(), room, RoleMember, true, []string{moved})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.JoinPreview(t.Context(), inv.Token)
	if err != nil || !p.Member || p.History {
		t.Fatalf("a member is shown what it is: %+v %v", p, err)
	}
	if s.book.Addrs(a.id)[0] != old {
		t.Fatal("the address was taken before a person said yes")
	}
	var reached []string
	s.onReached = func(node string) { reached = append(reached, node) }
	o, err := s.JoinAccept(t.Context(), inv.Token, p.ID, time.Minute)
	if err != nil || o.State != wire.JoinStateSigned || o.History {
		t.Fatalf("%+v %v", o, err)
	}
	if n := len(a.requests(room)); n != 0 || a.r.signs != signs {
		t.Fatalf("the admin was asked %d times and signed %d entries", n, a.r.signs-signs)
	}
	if !slices.Equal(reached, []string{a.id}) {
		t.Errorf("pulls are to go on at once with the admin, got %v", reached)
	}
	for when, s := range map[string]*Surface{"now": s, "after a restart": surface()} {
		if got := s.book.Addrs(a.id); len(got) == 0 || got[0] != moved {
			t.Errorf("%s it dials %v first, want %s", when, got, moved)
		}
		if silent, _ := s.book.Silent(a.id); len(silent) != 0 {
			t.Errorf("%s it is still said not to answer", when)
		}
	}
}

func TestAnInviteOfAnotherKeyMovesNoAddress(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, x := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "x", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	joinRoom(t, jn, a, b, room, RoleMember, false)
	s := &Surface{m: b.m, r: b.r, j: b.joiner(jn), book: addrbook.NewBook(), net: Network{State: NetworkOutbound}}
	if err := s.SeedBook(t.Context()); err != nil {
		t.Fatal(err)
	}
	jn.serveAt("elsewhere.test:9000", x) // another computer at the address the invite names
	inv, err := a.r.Invite(t.Context(), room, RoleMember, false, []string{"elsewhere.test:9000"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.JoinPreview(t.Context(), inv.Token); err == nil {
		t.Fatalf("a machine with another key showed terms: %+v", p)
	}
	if got := s.book.Addrs(a.id); !slices.Equal(got, []string{addrOf(a)}) {
		t.Fatalf("it dials %v", got)
	}
}

func TestAComputerThatAdvertisesOnlyANameIsNotCalledUnreachable(t *testing.T) {
	t.Parallel()
	r := NewReacher(nil, ReachOpts{Addrs: func() []string { return []string{"box.example.net:7423"} }})
	if got := r.Check(t.Context(), []string{"p1"}, true); got.State != ReachUnknown {
		t.Fatalf("%+v", got)
	}
}
