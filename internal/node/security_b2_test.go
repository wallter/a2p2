package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestRequestsWithEntriesFromKeysThatAreNotMembersAreCappedInFlight(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, _, room := pairWithHistory(t)
	heads, _ := a.r.rooms[room].logHeads()
	ws, err := a.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	a.r.mu.Lock()
	const n = 6
	errs := make(chan error, n)
	for i := range n {
		go func() {
			q := strangerOpening(room, heads)
			q.Log.Entries = []json.RawMessage{json.RawMessage(ws[0])}
			_, err := a.x.Serve(wire.WithSource(ctx, "198.51.100."+string(rune('1'+i))+":5000"), junkNode(i), q)
			errs <- err
		}()
	}
	limited := 0
	for range n - strangerEntriesInFlight {
		select {
		case err := <-errs:
			var pe *wire.PullError
			if !errors.As(err, &pe) || pe.Code != wire.CodeRateLimited {
				a.r.mu.Unlock()
				t.Fatalf("while %d wait for the lock: %v", strangerEntriesInFlight, err)
			}
			limited++
		case <-time.After(30 * time.Second):
			a.r.mu.Unlock()
			t.Fatalf("only %d refused at once; the rest waited for the rooms lock", limited)
		}
	}
	a.r.mu.Unlock()
	for range strangerEntriesInFlight {
		if err := <-errs; !isNotMember(err) {
			t.Fatalf("one served after the lock: %v", err)
		}
	}
}

func TestAFloodFromOneSourceDoesNotKeepOutAMachineItsOwnEntriesAdmit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, net, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	served := 0
	for i := range 2 * strangerSourceBurst {
		q := strangerOpening(room, heads)
		q.Log.Entries = []json.RawMessage{json.RawMessage(ws[0])}
		if _, err := b.x.Serve(wire.WithSource(ctx, "203.0.113.5:5000"), junkNode(i), q); isNotMember(err) {
			served++
		} else if pe := (*wire.PullError)(nil); !errors.As(err, &pe) || pe.Code != wire.CodeRateLimited {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if share := strangerSourceBurst / strangerMinCost; served != share {
		t.Fatalf("one source had %d requests with entries checked, its share is %d", served, share)
	}
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	if _, err := c.x.Pull(ctx, room, b.id, PullOpts{}); err != nil {
		t.Fatalf("an honest machine at another address, admitted by its own entries: %v", err)
	}
	if _, m := b.r.memberOf(room, c.id); !m {
		t.Fatal("b did not take the entries that admit c")
	}
}

func TestAnInvitesAddressesAreDialledAsGivenOnlyOnceTheJoinIsAccepted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	jn := newJoinNet()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	jn.serve(a)
	token := a.invite(room, "member", true)
	book := addrbook.NewBook()
	j := b.joiner(jn)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: book, Joiner: j, Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.JoinPreview(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Addrs(a.id); len(got) != 0 {
		t.Fatalf("a preview put %v in the book", got)
	}
	if given, _ := book.Rule(a.id, addrOf(a)); given {
		t.Fatal("a preview marked the invite's address as given")
	}
	if _, err := s.JoinAccept(ctx, token, p.ID, 0); err != nil {
		t.Fatal(err)
	}
	if given, why := book.Rule(a.id, addrOf(a)); !given || why != "" {
		t.Fatalf("after the accept: given %v, refused %q, book %v", given, why, book.Addrs(a.id))
	}
}

func TestNetCheckProbesMembersOnlyWhereThePullsWouldDial(t *testing.T) {
	t.Parallel()
	a, b, c, _, _ := dialBackRoom(t)
	var room string
	a.r.mu.Lock()
	for id := range a.r.rooms {
		if id != localRoomID(a.id) {
			room = id
		}
	}
	a.r.mu.Unlock()
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	// As stored rows: an address that was never given to this machine, as a store of an older run can hold.
	if err := a.m.st.SetPeerAddrs(t.Context(), b.id, []store.PeerAddr{
		{Node: b.id, Addr: "hub.example:7423", Source: store.AddrPeer, Seen: *a.clock},
		{Node: b.id, Addr: "127.0.0.1:6379", Source: store.AddrSelf, Seen: *a.clock},
	}); err != nil {
		t.Fatal(err)
	}
	book, err := addrbook.LoadBook(t.Context(), a.m.st)
	if err != nil {
		t.Fatal(err)
	}
	book.Learn(c.id, []string{"127.0.0.1:7424"}, *a.clock)
	lookups := 0
	pr := answerProber{
		b.id + " 192.168.1.9:7423": {Result: wire.ProbeReached},
		c.id + " 127.0.0.1:7424":   {Result: wire.ProbeReached},
	}
	s, err := OpenSurface(context.Background(), a.m, a.r, SurfaceOpts{Name: "a", Book: book, Probe: pr,
		Network: Network{State: NetworkOutbound},
		Resolve: func(context.Context, string) ([]netip.Addr, error) {
			lookups++
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.9")}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := s.NetCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]wire.AddrCheck{}
	for _, m := range nc.Members {
		if !m.Reached {
			t.Errorf("%s not reached", m.Name)
		}
		for _, ac := range m.Addrs {
			got[ac.Addr] = ac
		}
	}
	if r := got["127.0.0.1:6379"]; r.Result != wire.ProbeNotTried || !strings.Contains(r.Detail, "loopback") {
		t.Errorf("a refused stored address: %+v", r)
	}
	if r := got["hub.example:7423"]; r.Result != wire.ProbeReached || !strings.Contains(r.Detail, "192.168.1.9") {
		t.Errorf("a name: %+v", r)
	}
	if r := got["127.0.0.1:7424"]; r.Result != wire.ProbeReached {
		t.Errorf("an invite's address: %+v", r)
	}
	if lookups != 1 {
		t.Errorf("%d lookups, want 1", lookups)
	}
}

func TestAStrangersEntriesAreChargedPerEntryAndAFullBatchIsAdmitted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, _, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	full := make([]json.RawMessage, wire.MaxLogEntries)
	for i := range full {
		full[i] = json.RawMessage(ws[i%len(ws)])
	}
	ask := func(i int, src string, entries []json.RawMessage) error {
		q := strangerOpening(room, heads)
		q.Log.Entries = entries
		_, err := b.x.Serve(wire.WithSource(ctx, src), junkNode(i), q)
		return err
	}
	limited := func(err error) bool {
		var pe *wire.PullError
		return errors.As(err, &pe) && pe.Code == wire.CodeRateLimited && pe.RetryAfter > 0
	}
	for i, src := range []string{"198.51.100.1:5000", "198.51.100.2:5000"} {
		for j := range 2 {
			if err := ask(10*i+j, src, full); !isNotMember(err) {
				t.Fatalf("full batch %d from source %d: %v", j+1, i+1, err)
			}
		}
		if err := ask(10*i+2, src, full[:1]); !limited(err) {
			t.Fatalf("one more entry from source %d: %v", i+1, err)
		}
	}
	if err := ask(30, "198.51.100.3:5000", full[:1]); !limited(err) {
		t.Fatalf("a third source past the machine's budget: %v", err)
	}
}

func TestAStrangersRetryAfterIsTheLongerOfTheSourceAndMachineWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, _, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	full := make([]json.RawMessage, wire.MaxLogEntries)
	for i := range full {
		full[i] = json.RawMessage(ws[i%len(ws)])
	}
	n := 0
	ask := func(src string, entries []json.RawMessage) error {
		n++
		q := strangerOpening(room, heads)
		q.Log.Entries = entries
		_, err := b.x.Serve(wire.WithSource(ctx, src), junkNode(n), q)
		return err
	}
	const a, c, d = "198.51.100.1:5000", "198.51.100.2:5000", "198.51.100.3:5000"

	for _, step := range []struct {
		src     string
		entries []json.RawMessage
	}{{a, full}, {a, full}, {c, full}, {c, full[:strangerMinCost]}, {d, full[:wire.MaxLogEntries-strangerMinCost]}} {
		if err := ask(step.src, step.entries); !isNotMember(err) {
			t.Fatalf("%s with %d entries: %v", step.src, len(step.entries), err)
		}
	}

	err = ask(c, full)
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Code != wire.CodeRateLimited {
		t.Fatalf("a full batch past both budgets: %v", err)
	}
	if pe.RetryAfter < 7*time.Second {
		t.Fatalf("Retry-After %v: the source's wait, not the machine's", pe.RetryAfter)
	}

	b.x.mu.Lock()
	b.x.strangerBusy = strangerEntriesInFlight
	b.x.mu.Unlock()
	err = ask(a, full)
	b.x.mu.Lock()
	b.x.strangerBusy = 0
	b.x.mu.Unlock()
	if !errors.As(err, &pe) || pe.Code != wire.CodeRateLimited || pe.RetryAfter < 31*time.Second {
		t.Fatalf("in flight full, a source 32 s short: %v", err)
	}
	*b.clock = b.clock.Add(8 * time.Second)
	if err := ask(c, full); !isNotMember(err) {
		t.Fatalf("the retry after Retry-After: %v", err)
	}
}

func TestOneEntryRequestsFromStrangersAreAdmittedAtMostFourASecond(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, b, _, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	admitted := func(tries int) int {
		got := 0
		for range tries {
			n++
			q := strangerOpening(room, heads)
			q.Log.Entries = []json.RawMessage{json.RawMessage(ws[0])}
			src := fmt.Sprintf("10.%d.%d.1:5000", n/256, n%256)
			if _, err := b.x.Serve(wire.WithSource(ctx, src), junkNode(n), q); isNotMember(err) {
				got++
			} else if pe := (*wire.PullError)(nil); !errors.As(err, &pe) || pe.Code != wire.CodeRateLimited {
				t.Fatalf("request %d: %v", n, err)
			}
		}
		return got
	}
	if got, want := admitted(200), strangerEntriesBurst/strangerMinCost; got != want {
		t.Fatalf("after a quiet spell %d admitted, want %d", got, want)
	}
	*b.clock = b.clock.Add(time.Second)
	if got := admitted(20); got != 4 {
		t.Fatalf("in the next second %d admitted, want 4", got)
	}
}
