package node

// The review of D71 (group B, second round): admission of non-members
// that carry entries under contention, an invite's addresses only once
// accepted, and net check dialling only what the pulls would.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// At most strangerEntriesInFlight such requests are served at a time:
// while the rooms lock is held elsewhere, two wait for it and the rest
// are refused 429 at once, without waiting. The token burst is not a cap
// on requests in flight; this is.
func TestRequestsWithEntriesFromKeysThatAreNotMembersAreCappedInFlight(t *testing.T) {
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
			_, err := a.x.Serve(WithSource(ctx, "198.51.100."+string(rune('1'+i))+":5000"), junkNode(i), q)
			errs <- err
		}()
	}
	limited := 0
	for range n - strangerEntriesInFlight {
		select {
		case err := <-errs:
			var pe *PullError
			if !errors.As(err, &pe) || pe.Code != CodeRateLimited {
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

// Admission under a flood: one hostile source sends request after
// request that carries entries, each one served before the next (so the
// cap on requests in flight never stops it), with the clock still. It
// takes its source's share (two full batches of entries) and no more.
// Without the share it would take the whole machine's budget and the
// machine that its own entries admit, at another address, would be
// refused 429; with it, that machine is served at once.
func TestAFloodFromOneSourceDoesNotKeepOutAMachineItsOwnEntriesAdmit(t *testing.T) {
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
		if _, err := b.x.Serve(WithSource(ctx, "203.0.113.5:5000"), junkNode(i), q); isNotMember(err) {
			served++
		} else if pe := (*PullError)(nil); !errors.As(err, &pe) || pe.Code != CodeRateLimited {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if share := strangerSourceBurst / strangerMinCost; served != share { // one entry each, charged the least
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

// F5 (the review of D71): previewing an invite dials its addresses (the
// person ran the join with it), but puts nothing in the address book; a
// preview that is left there leaves nothing. Accepting marks them as
// given, to be dialled as written.
func TestAnInvitesAddressesAreDialledAsGivenOnlyOnceTheJoinIsAccepted(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	jn := newJoinNet()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	jn.serve(a)
	token := a.invite(room, "member", true)
	book := NewAddrBook()
	j := b.joiner(jn)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: book, Joiner: j, Network: Network{State: NetworkOutbound}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.JoinPreview(ctx, token, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.Addrs(a.id); len(got) != 0 {
		t.Fatalf("a preview put %v in the book", got)
	}
	if given, _ := book.Rule(a.id, addrOf(a)); given {
		t.Fatal("a preview marked the invite's address as given")
	}
	if _, err := s.JoinAccept(ctx, token, p.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	if given, why := book.Rule(a.id, addrOf(a)); !given || why != "" {
		t.Fatalf("after the accept: given %v, refused %q, book %v", given, why, book.Addrs(a.id))
	}
}

// F5, F54 (the review of D71): net check probes a member's addresses as
// the pulls would dial them. An address the rule refuses (a loopback one
// stored by an earlier version) is not probed and is reported not tried,
// with why; a name is looked up once and probed only at the addresses it
// gives that the rule allows, so "reached" is what the pulls would reach;
// an address from an invite the person accepted is probed as given.
func TestNetCheckProbesMembersOnlyWhereThePullsWouldDial(t *testing.T) {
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
	book := NewAddrBook()
	book.Listed(b.id, []string{"hub.example:7423"}, *a.clock)
	book.add(b.id, []string{"127.0.0.1:6379"}, "self", *a.clock, false, false) // as an earlier version stored it
	book.Learn(c.id, []string{"127.0.0.1:7424"}, *a.clock)                     // an accepted invite
	lookups := 0
	pr := answerProber{
		b.id + " 192.168.1.9:7423": {Result: ProbeReached},
		c.id + " 127.0.0.1:7424":   {Result: ProbeReached},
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
	got := map[string]AddrCheck{}
	for _, m := range nc.Members {
		if !m.Reached {
			t.Errorf("%s not reached", m.Name)
		}
		for _, ac := range m.Addrs {
			got[ac.Addr] = ac
		}
	}
	if r := got["127.0.0.1:6379"]; r.Result != ProbeNotTried || !strings.Contains(r.Detail, "loopback") {
		t.Errorf("a refused stored address: %+v", r)
	}
	if r := got["hub.example:7423"]; r.Result != ProbeReached || !strings.Contains(r.Detail, "192.168.1.9") {
		t.Errorf("a name: %+v", r)
	}
	if r := got["127.0.0.1:7424"]; r.Result != ProbeReached {
		t.Errorf("an invite's address: %+v", r)
	}
	if lookups != 1 {
		t.Errorf("%d lookups, want 1", lookups)
	}
}

// A stranger's requests with log entries are charged per entry, since
// each entry is a signature checked under the rooms lock: two full
// batches (MaxLogEntries each: a first attempt and the whole log) are
// admitted from a quiet source, and then that source is refused 429 even
// for one entry; another source still gets two, the machine's budget
// holding four; a third is refused. The clock is still, so nothing
// refills.
func TestAStrangersEntriesAreChargedPerEntryAndAFullBatchIsAdmitted(t *testing.T) {
	ctx := context.Background()
	_, b, _, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	full := make([]json.RawMessage, MaxLogEntries)
	for i := range full {
		full[i] = json.RawMessage(ws[i%len(ws)])
	}
	ask := func(i int, src string, entries []json.RawMessage) error {
		q := strangerOpening(room, heads)
		q.Log.Entries = entries
		_, err := b.x.Serve(WithSource(ctx, src), junkNode(i), q)
		return err
	}
	limited := func(err error) bool {
		var pe *PullError
		return errors.As(err, &pe) && pe.Code == CodeRateLimited && pe.RetryAfter > 0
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

// A 429 to a stranger's entries names the longer of its two waits: here
// the source is one second short of a full batch and the machine about
// eight, so Retry-After is the machine's, not the source's, and a retry
// after that long is admitted. With the in-flight cap full, it is the
// longest of the in-flight delay and both waits. Nothing is spent by a
// refusal.
func TestAStrangersRetryAfterIsTheLongerOfTheSourceAndMachineWaits(t *testing.T) {
	ctx := context.Background()
	_, b, _, room := pairWithHistory(t)
	heads, _ := b.r.rooms[room].logHeads()
	ws, err := b.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	full := make([]json.RawMessage, MaxLogEntries)
	for i := range full {
		full[i] = json.RawMessage(ws[i%len(ws)])
	}
	n := 0
	ask := func(src string, entries []json.RawMessage) error {
		n++
		q := strangerOpening(room, heads)
		q.Log.Entries = entries
		_, err := b.x.Serve(WithSource(ctx, src), junkNode(n), q)
		return err
	}
	const a, c, d = "198.51.100.1:5000", "198.51.100.2:5000", "198.51.100.3:5000"
	// a takes its share (512), c 264 (248 left of its share) and d 248:
	// the machine's 1,024 are spent.
	for _, step := range []struct {
		src     string
		entries []json.RawMessage
	}{{a, full}, {a, full}, {c, full}, {c, full[:strangerMinCost]}, {d, full[:MaxLogEntries-strangerMinCost]}} {
		if err := ask(step.src, step.entries); !isNotMember(err) {
			t.Fatalf("%s with %d entries: %v", step.src, len(step.entries), err)
		}
	}
	// c asks a full batch: its source is 8 entries short (1 s at 8 a
	// second), the machine 256 short (8 s at 32 a second).
	err = ask(c, full)
	var pe *PullError
	if !errors.As(err, &pe) || pe.Code != CodeRateLimited {
		t.Fatalf("a full batch past both budgets: %v", err)
	}
	if pe.RetryAfter < 7*time.Second {
		t.Fatalf("Retry-After %v: the source's wait, not the machine's", pe.RetryAfter)
	}
	// With the in-flight cap full, a's full batch is told the longest
	// wait: its source's share is empty (32 s at 8 a second), longer than
	// the in-flight delay or the machine's wait (8 s each).
	b.x.mu.Lock()
	b.x.strangerBusy = strangerEntriesInFlight
	b.x.mu.Unlock()
	err = ask(a, full)
	b.x.mu.Lock()
	b.x.strangerBusy = 0
	b.x.mu.Unlock()
	if !errors.As(err, &pe) || pe.Code != CodeRateLimited || pe.RetryAfter < 31*time.Second {
		t.Fatalf("in flight full, a source 32 s short: %v", err)
	}
	*b.clock = b.clock.Add(8 * time.Second)
	if err := ask(c, full); !isNotMember(err) {
		t.Fatalf("the retry after Retry-After: %v", err)
	}
}

// Requests from strangers that each carry one entry are charged
// strangerMinCost entries apiece, since deciding even one may cost a
// replay under the rooms lock: from as many sources, the machine admits
// 1,024 / 8 = 128 after a quiet spell and then 4 a second, as when the
// budget counted requests.
func TestOneEntryRequestsFromStrangersAreAdmittedAtMostFourASecond(t *testing.T) {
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
			if _, err := b.x.Serve(WithSource(ctx, src), junkNode(n), q); isNotMember(err) {
				got++
			} else if pe := (*PullError)(nil); !errors.As(err, &pe) || pe.Code != CodeRateLimited {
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
