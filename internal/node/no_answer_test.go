package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type deadProbe struct{}

func (deadProbe) Probe(_ context.Context, _, addr string) wire.AddrCheck {
	return wire.AddrCheck{Addr: addr, Result: wire.ProbeRefused}
}

// dialRig is b, which holds the room of the admin a and dials it at an address.
func dialRig(t *testing.T) (a, b *pnode, s *Surface, book *addrbook.Book, room, agent string, clock *time.Time) {
	t.Helper()
	a, b, _, room, _, clock = quietRig(t)
	book = addrbook.NewBook()
	book.Learn(a.id, []string{"192.0.2.1:7443"}, *clock)
	s, err := OpenSurface(t.Context(), b.m, b.r, SurfaceOpts{Name: "bee", Book: book, Probe: deadProbe{}, Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(t.Context(), "claude", "lead2", "")
	if err != nil {
		t.Fatal(err)
	}
	return a, b, s, book, room, ag.ID, clock
}

func TestAComputerThatAnswersNoLongerIsNamedWithTheRepairAfterTwoFailedRounds(t *testing.T) {
	t.Parallel()
	a, b, s, book, room, agent, clock := dialRig(t)
	const repair = "If its address changed, run a2p2 invite team there and a2p2 join here."
	said := func() (status, post, addressed string) {
		t.Helper()
		st, err := s.Status(t.Context())
		if err != nil || len(st.Peers) != 1 {
			t.Fatalf("%+v %v", st.Peers, err)
		}
		if n := st.Peers[0].NoAnswer; n != nil {
			status = n.Text
		}
		if of := s.SilentText(a.id); of != status {
			t.Errorf("Remote Control says %q, status %q", of, status)
		}
		return status, notesOf(t, s, SendInput{Agent: agent, Room: room, Text: "@everyone hello"}),
			notesOf(t, s, SendInput{Agent: agent, Room: room, Text: "hello", To: []string{"w@" + short(a.id)}})
	}
	silent := func(want bool) {
		t.Helper()
		status, post, addressed := said()
		for where, text := range map[string]string{"status": status, "a post": post, "a message": addressed} {
			if strings.Contains(text, "does not answer at 192.0.2.1:7443 since "+timeShown(*clock)) != want || strings.Contains(text, repair) != want {
				t.Errorf("%s: %q, want the repair: %v", where, text, want)
			}
		}
	}
	*clock = clock.Add(time.Minute)
	book.Failed(a.id, "192.0.2.1:7443", *clock)
	silent(false)
	book.Failed(a.id, "192.0.2.1:7443", *clock)
	silent(true)

	nc, err := s.NetCheck(t.Context())
	if err != nil || len(nc.Members) != 1 || nc.Members[0].NoAnswer == nil || !strings.HasSuffix(nc.Members[0].NoAnswer.Text, repair) {
		t.Fatalf("net check: %+v %v", nc, err)
	}

	*clock = clock.Add(time.Second)
	a.mustPull(room, b, PullOpts{}) // it came in by itself
	silent(false)
}

func TestAComputerThatCannotInviteIsNotAskedTo(t *testing.T) {
	t.Parallel()
	a, _, _, room, _, clock := quietRig(t)
	book, bee := addrbook.NewBook(), ""
	for _, n := range a.state(room).Members {
		if n != a.id {
			bee = n
		}
	}
	book.Learn(bee, []string{"192.0.2.7:7443"}, *clock)
	s, err := OpenSurface(t.Context(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(time.Minute)
	for range 2 {
		book.Failed(bee, "192.0.2.7:7443", *clock)
	}
	st, err := s.Status(t.Context())
	if err != nil || st.Peers[0].NoAnswer == nil {
		t.Fatalf("%+v %v", st.Peers, err)
	}
	if text := st.Peers[0].NoAnswer.Text; strings.Contains(text, "invite") || !strings.Contains(text, "it tells the new one") {
		t.Fatal(text)
	}
}

func TestARoomThatNoOtherComputerTookFromForAWhileSaysSoWithoutAReason(t *testing.T) {
	t.Parallel()
	a, b, s, _, room, agent, clock := dialRig(t)
	last := *clock
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id}) // b is not told
	says := func(want bool) {
		t.Helper()
		text := AloneText(last)
		if n := notesOf(t, s, SendInput{Agent: agent, Room: room, Text: "@everyone hello"}); strings.Contains(n, text) != want || strings.Contains(n, "remove") {
			t.Errorf("a post says %q, want %q: %v", n, text, want)
		}
		rooms, err := s.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rooms.Rooms {
			if alone := !r.AloneSince.IsZero(); alone != (want && r.ID == room) {
				t.Errorf("room %s alone since %v", r.Label, r.AloneSince)
			}
		}
	}
	*clock = last.Add(AloneAfter - time.Second)
	says(false)
	*clock = last.Add(AloneAfter)
	says(true)
}
