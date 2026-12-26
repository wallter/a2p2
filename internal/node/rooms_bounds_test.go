package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func signedEntryBy(t *testing.T, c, n *lnode, room string, seq int64, prev string, parents []string, name string) *core.Entry {
	t.Helper()
	ps := slices.Clone(parents)
	if prev != "" && !slices.Contains(ps, prev) {
		ps = append(ps, prev)
	}
	e, err := core.NewEntry(c.key, core.EntryFields{Room: room, Seq: seq, Prev: prev, Parents: ps,
		Kind: core.EntryAdd, Target: n.id, Name: name, Created: n.clock.Add(0), TargetKey: testKeys(n.id)})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func receiveOne(t *testing.T, n *lnode, room string, e *core.Entry) EntryResult {
	t.Helper()
	res, err := n.r.Receive(context.Background(), room, 0, e.Wire())
	if err != nil {
		t.Fatal(err)
	}
	return res[0]
}

func floodHeldOn(t *testing.T, a, c *lnode, room, missing string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if x := receiveOne(t, a, room, signedEntryBy(t, c, a, room, 1, "", []string{missing}, fmt.Sprintf("x%d", i))); x.Disposition != members.Held {
			t.Fatalf("entry %d: %s %s", i, x.Disposition, x.Reason)
		}
	}
}

func checkKept(t *testing.T, a *lnode, room, when string, want map[string]int) {
	t.Helper()
	rows, total := rowsByState(t, a, room), 0
	for _, n := range want {
		total += n
	}
	for s, n := range want {
		if rows[s] != n {
			t.Fatalf("%s: rows %v, want %v", when, rows, want)
		}
	}
	if len(logRows(t, a, room)) != total {
		t.Fatalf("%s: rows %v, want %v", when, rows, want)
	}
	if a.r.isQuarantined(room) {
		t.Fatalf("%s: the room was set aside", when)
	}
}

func TestHeldEntriesReleasedAsInvalidKeepToTheBound(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	c, d := newLNode(t, "c", a.clock), newLNode(t, "d", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	b.pull(room, a)
	b.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	floodHeldOn(t, a, c, room, entryFor(t, b, room, core.EntryAdd, d.id), MaxInvalidKept+44)
	a.pull(room, b)
	want := map[string]int{store.LogAccepted: 4, string(members.Invalid): MaxInvalidKept}
	checkKept(t, a, room, "after the batch", want)
	a.restart()
	checkKept(t, a, room, "after a restart", want)
	if st := a.state(room); !slices.Contains(st.Members, d.id) {
		t.Fatalf("members %v", st.Members)
	}
	a.pull(room, b)
	e := newLNode(t, "e", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	if st := a.state(room); !slices.Contains(st.Members, e.id) {
		t.Fatalf("the admin's add did not apply: %v", st.Members)
	}
}

func TestOverBoundsCountsRowsTheBatchMovesIntoABound(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		res   members.Result
		limit int
	}{
		{"invalid", members.Result{Disposition: members.Invalid, Reason: members.ReasonNoAdminGrant}, MaxInvalidKept},
		{"refused dependants", members.Result{Disposition: members.Refused, Reason: members.ReasonRefusedParent}, MaxRefusedDependants},
	} {
		const extra = 44
		rl := &roomLog{state: map[string]store.LogRow{}}
		final := map[string]members.Result{}
		var ids []string
		for i := 0; i < c.limit+extra; i++ {
			id := fmt.Sprintf("%04d", i)
			ids = append(ids, id)
			rl.state[id] = store.LogRow{ID: id, State: store.LogHeld, Batch: int64(1 + i/10), Pos: i%10 + 1}
			x := c.res
			x.ID = id
			final[id] = x
		}
		over := (&Rooms{}).overBounds(rl, nil, final)
		slices.Sort(over)
		if !slices.Equal(over, ids[c.limit:]) {
			t.Fatalf("%s: over %d rows %v, want the latest %d", c.name, len(over), over, extra)
		}
	}
}

func TestBoundsAndBatchesThatChangeNothing(t *testing.T) {
	t.Parallel()
	a, b, room := twoAdmins(t)
	b.m.testHook = func(p string) error {
		if p == "ingest:apply" {
			return errors.New("a batch that changes nothing reached the store")
		}
		return nil
	}
	b.pull(room, a)
	b.m.testHook = nil

	seen := map[[2]int64]bool{}
	for _, r := range logRows(t, b, room) {
		k := [2]int64{r.Batch, int64(r.Pos)}
		if seen[k] {
			t.Fatalf("arrival position %v used twice", k)
		}
		seen[k] = true
	}

	other := a.create("other")
	target := fakeNode
	for i := 0; i < MaxPendingRequests; i++ {
		a.propose(other, Change{Kind: core.EntryAdd, Target: target(i), Name: "x"})
	}
	if _, err := proposeAnyKnown(a.r, context.Background(), other, Change{Kind: core.EntryAdd, Target: target(999), Name: "x"}); err == nil ||
		!strings.Contains(err.Error(), ReasonTooMany) {
		t.Fatalf("over the request cap: %v", err)
	}

	d := newLNode(t, "d", a.clock)
	addD := a.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	fork := signFork(t, a, room, addD.Entry, b.id)
	obs := newLNode(t, "obs", a.clock)
	obs.pin(room, a)
	obs.pull(room, a)
	wires := [][]byte{fork}
	prev, parents := "", []string{coreID(t, fork)}
	for i := 1; i <= MaxRefusedDependants+3; i++ {
		e, err := core.NewEntry(d.key, core.EntryFields{Room: room, Seq: int64(i), Prev: prev, Parents: parents,
			Kind: core.EntryAdd, Target: a.id, TargetKey: testKeys(a.id), Name: "x", Created: *a.clock})
		if err != nil {
			t.Fatal(err)
		}
		wires = append(wires, e.Wire())
		prev, parents = e.ID(), []string{e.ID()}
	}
	res, err := obs.r.Receive(context.Background(), room, 0, wires...)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Disposition != members.Refused || res[0].Reason != members.ReasonForkRefused {
		t.Fatalf("evidence: %+v", res[0])
	}
	refused, dropped := 0, 0
	for _, x := range res[1:] {
		switch {
		case x.Disposition == members.Refused:
			refused++
		case x.Disposition == members.Dropped && x.Reason == ReasonOverLimit:
			dropped++
		}
	}
	if refused != MaxRefusedDependants || dropped != 3 {
		t.Fatalf("refused %d, dropped %d", refused, dropped)
	}
	st := obs.state(room)
	obs.restart()
	sameState(t, "bounded room after restart", st, obs.state(room))
	if info, _ := obs.r.Info(context.Background(), room); len(info.Forks) != 1 {
		t.Fatalf("fork evidence: %+v", info.Forks)
	}
}

func coreID(t *testing.T, wire []byte) string {
	t.Helper()
	e, err := core.ParseEntry(wire)
	if err != nil {
		t.Fatal(err)
	}
	return e.ID()
}

func TestRemovedMachineMarksItsOwnRecordsAndStreamsOverTheHeadLimitAreRefused(t *testing.T) {
	t.Parallel()
	a, _, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	c.pin(room, a)
	c.pull(room, a)
	c.register("carol")
	c.register("cid")
	a.change(room, Change{Kind: core.EntryRemove, Target: c.id})
	c.pull(room, a)
	c.send(room, "carol", "still writing")
	if es := c.inbox(room, "cid"); len(es) != 1 || !es[0].AuthorRemoved {
		t.Fatalf("own reader: %+v", es)
	}

	var outs []store.Outcome
	for i := 0; i <= maxHeadsPerAuthor; i++ {
		x := newLNodeAs(t, "b"+string(rune('a'+i)), "b", a.clock)
		x.pin(room, a)
		x.register("bob")
		x.send(room, "bob", "hi")
		for _, r := range x.records(room) {
			outs = append(outs, a.take(r))
		}
	}
	if last := outs[len(outs)-1]; last != store.OutcomeTooManyHeads {
		t.Fatalf("the 17th stream: %s", last)
	}
	e := newLNode(t, "e", a.clock)
	q := a.propose(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	if _, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{}); err != nil {
		t.Fatalf("a grant with %d heads of one author: %v", maxHeadsPerAuthor, err)
	}
}
