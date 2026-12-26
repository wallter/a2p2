package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func TestRequestsWithEntriesFromKeysThatAreNotMembersShareOneBudgetAndLeaveNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, _, _, room := pairWithHistory(t)
	heads, _ := a.r.rooms[room].logHeads()
	ws, err := a.r.Offer(room)
	if err != nil {
		t.Fatal(err)
	}
	before := exchangeSizes(a.x)
	entries := []json.RawMessage{json.RawMessage(ws[0]), json.RawMessage(`{"not":"an entry"}`)}
	for i := range 100 {
		q := strangerOpening(fmt.Sprintf("r_%032x", 0xdead00+i), heads)
		q.Log.Entries = entries
		if _, err := a.x.Serve(wire.WithSource(ctx, "198.51.100.1:5000"), junkNode(i), q); !isNotMember(err) {
			t.Fatalf("a room not held: %v", err)
		}
	}
	refused, limited := 0, 0
	admitted := strangerEntriesBurst / max(len(entries), strangerMinCost)
	for i := range 3 * admitted {
		q := strangerOpening(room, heads)
		q.Log.Entries = entries
		src := fmt.Sprintf("10.%d.%d.1:5000", i/256, i%256)
		_, err := a.x.Serve(wire.WithSource(ctx, src), junkNode(i), q)
		var pe *wire.PullError
		switch {
		case isNotMember(err):
			refused++
		case errors.As(err, &pe) && pe.Code == wire.CodeRateLimited && pe.RetryAfter > 0:
			limited++
		default:
			t.Fatalf("stranger %d: %v", i, err)
		}
	}
	if refused != admitted || limited != 2*admitted {
		t.Fatalf("%d refused, %d rate limited; want %d and %d", refused, limited, admitted, 2*admitted)
	}
	if after := exchangeSizes(a.x); after != before {
		t.Fatalf("strangers with entries changed what the exchange keeps from %v to %v", before, after)
	}
	*a.clock = a.clock.Add(time.Second)
	q := strangerOpening(room, heads)
	q.Log.Entries = []json.RawMessage{json.RawMessage(ws[0])}
	if _, err := a.x.Serve(ctx, junkNode(99), q); !isNotMember(err) {
		t.Fatalf("after a second: %v", err)
	}
}

func TestAMachineAdmittedByEntriesInItsOwnRequestIsStillServed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, net, room := pairWithHistory(t)
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	if _, m := b.r.memberOf(room, c.id); m {
		t.Fatal("b already knows c")
	}
	if _, err := c.x.Pull(ctx, room, b.id, PullOpts{}); err != nil {
		t.Fatalf("c pulls from b with the entries that admit it: %v", err)
	}
	if _, m := b.r.memberOf(room, c.id); !m {
		t.Fatal("b did not take the entries that admit c")
	}
	b.x.mu.Lock()
	_, heard := b.x.heard[[2]string{room, c.id}]
	b.x.mu.Unlock()
	if !heard {
		t.Fatal("b keeps nothing of c, now a member")
	}
}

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
