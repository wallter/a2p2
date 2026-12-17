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

// floodAtFirstPosition has member c sign n entries at its first position,
// each having seen parent, and gives them to a one by one. It returns the
// count of each disposition and reason.
func floodAtFirstPosition(t *testing.T, a, c *lnode, room, parent string, n int) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for i := 0; i < n; i++ {
		f := core.EntryFields{Room: room, Seq: 1, Parents: []string{parent}, Kind: core.EntryAdd,
			Target: a.id, Name: fmt.Sprintf("x%d", i), Created: a.clock.Add(0), TargetKey: testKeys(a.id)}
		e, err := core.NewEntry(c.key, f)
		if err != nil {
			t.Fatal(err)
		}
		res, err := a.r.Receive(context.Background(), room, 0, e.Wire())
		if err != nil {
			t.Fatal(err)
		}
		counts[string(res[0].Disposition)+"/"+res[0].Reason]++
	}
	return counts
}

// entryFor returns the id of a's entry of kind kind naming target.
func entryFor(t *testing.T, a *lnode, room string, kind core.EntryKind, target string) string {
	t.Helper()
	for id, v := range a.r.rooms[room].ents {
		if v.Fields().Kind == kind && v.Fields().Target == target {
			return id
		}
	}
	t.Fatalf("no %s entry for %s", kind, target)
	return ""
}

func rowsByState(t *testing.T, a *lnode, room string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, r := range logRows(t, a, room) {
		out[r.State]++
	}
	return out
}

// A member never named in an admin grant signs 600 entries at its first
// position. Each is invalid (members machine rule 4); the room keeps at
// most MaxInvalidKept of them and takes none of the rest, keeps its own
// three entries, and an admin's later add still applies.
//
// Requirements: T9, A4
func TestEntriesOfAMemberNeverMadeAnAdminAreRefusedAndBounded(t *testing.T) {
	a, _, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	addC := entryFor(t, a, room, core.EntryAdd, c.id)
	const n = 600
	counts := floodAtFirstPosition(t, a, c, room, addC, n)
	invalid := string(members.Invalid) + "/" + members.ReasonNoAdminGrant
	over := string(members.Dropped) + "/" + ReasonOverLimit
	if counts[invalid] != MaxInvalidKept || counts[over] != n-MaxInvalidKept {
		t.Fatalf("results %v", counts)
	}
	rows := rowsByState(t, a, room)
	if rows[store.LogAccepted] != 3 || rows[string(members.Invalid)] != MaxInvalidKept || len(logRows(t, a, room)) != 3+MaxInvalidKept {
		t.Fatalf("rows %v", rows)
	}
	d := newLNode(t, "d", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: d.id, Name: "dee"})
	if st := a.state(room); !slices.Contains(st.Members, d.id) {
		t.Fatalf("the admin's add did not apply: %v", st.Members)
	}
}
