package node

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// signedEntryBy is c's entry at position seq after prev, naming parents (and
// prev), that would add n's machine again: it has no effect.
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

// floodHeldOn has c sign n entries at its first position, each naming
// only missing, and gives them to a; each waits.
func floodHeldOn(t *testing.T, a, c *lnode, room, missing string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if x := receiveOne(t, a, room, signedEntryBy(t, c, a, room, 1, "", []string{missing}, fmt.Sprintf("x%d", i))); x.Disposition != members.Held {
			t.Fatalf("entry %d: %s %s", i, x.Disposition, x.Reason)
		}
	}
}

// checkKept fails unless a's log of room has want rows in each state and
// no others, and the room is not set aside.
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

// A member never named in an admin grant signs more than MaxInvalidKept
// entries at its first position, each naming an entry the machine does
// not hold yet, so all wait. When that entry arrives they all turn
// invalid in its batch, and the room keeps MaxInvalidKept of them, the
// rest leaving the log in the same commit; a restart decides the same.
//
// Requirements: T9, A4
func TestHeldEntriesReleasedAsInvalidKeepToTheBound(t *testing.T) {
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

// overBounds counts the rows a batch moves into a bounded class, for
// both bounds: of rows that waited and now turn invalid or refused as
// dependants, it returns the latest beyond the bound. (A machine does not
// release an entry waiting for one it refuses, so the daemon tests reach
// only the invalid bound this way.)
//
// Requirements: T9, A4
func TestOverBoundsCountsRowsTheBatchMovesIntoABound(t *testing.T) {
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
