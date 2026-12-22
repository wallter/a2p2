package members

import (
	"strconv"
	"testing"
)

func TestMalformedChainEntryReservesNoPosition(t *testing.T) {
	t.Parallel()
	r := newRoom(t, "A")
	mkB := r.admin("A", "B")
	b1 := r.add("B", "P", r.all()...)
	h := r.all()

	badPrev := newEntry(entry{Author: "B", Seq: 2, Prev: mkB, Kind: kAdd, Target: "X", Parents: h})

	badSeq := newEntry(entry{Author: "B", Seq: 3, Prev: b1, Kind: kAdd, Target: "Y", Parents: h})
	b2 := r.add("B", "D", h...)
	b3 := r.add("B", "Q", r.all()...)
	m := machineWith(r.entries(h...))
	m.receive(badPrev, badSeq)
	m.receive(r.byID[b2], r.byID[b3])
	if !holds(m, b2, b3) {
		t.Fatal("a malformed entry kept B's valid entry out")
	}
	if len(m.Evidence()) != 0 {
		t.Fatalf("fork evidence recorded from a malformed entry: %v", m.Evidence())
	}
	for _, e := range m.offer() {
		if e.ID == badPrev.ID || e.ID == badSeq.ID {
			t.Fatal("a malformed entry is passed on")
		}
	}
	if m.invalid[badPrev.ID] == "" || m.invalid[badSeq.ID] == "" {
		t.Fatalf("malformed entries refused without a reason: %v", m.invalid)
	}
	st := final.resolveRoom(r.root, append(m.entries(), badPrev, badSeq))
	wantReason(t, st, badPrev.ID, ReasonBadChain)
	wantReason(t, st, badSeq.ID, ReasonBadChain)
	wantList(t, "members", st.Members, "A", "B", "D", "P", "Q")
}

func TestSecondCreateIsRefusedAndDoesNotEmptyTheRoom(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	want := r.state(final)
	for _, k := range []string{"A", "B", "C", "Z"} {
		extra := newEntry(entry{Author: k, Seq: 1, Kind: kCreate})
		m := machineWith(r.entries(r.all()...))
		m.receive(extra)
		if holds(m, extra.ID) && extra.ID != r.root {
			t.Fatalf("%s: machine accepted a second create", k)
		}
		if len(m.Evidence()) != 0 {
			t.Fatalf("%s: a second create recorded fork evidence", k)
		}
		if !sameState(m.State(), want) {
			t.Fatalf("%s: second create changed the machine: %v", k, m.State().Members)
		}
		st := final.resolveRoom(r.root, append(r.entries(r.all()...), extra))
		if extra.ID != r.root {
			wantReason(t, st, extra.ID, ReasonOtherCreate)
			delete(st.Effects, extra.ID)
		}
		if !sameState(st, want) {
			t.Fatalf("%s: Resolve with a second create gave %v / %v", k, st.Admins, st.Members)
		}
	}
}

func TestOfferReplaysIntoAFreshMachineWithNothingHeld(t *testing.T) {
	t.Parallel()
	r, _ := threeAdmins(t)
	r.admin("A", "D", r.all()...)
	r.admin("B", "D", r.all()...)
	h0 := r.all()
	lastB := r.last["B"]
	addD := r.add("B", "D", h0...)
	addE := r.fork("B", lastB.Seq+1, lastB.ID, kAdd, "E", h0...)
	r.remove("A", "B", append(h0, addD)...)
	r.add("C", "F", r.all()...)
	m := machineWith(nil)
	for _, id := range sortedKeys(r.byID) {
		m.receive(r.byID[id])
	}
	m.receive(r.byID[addE])
	first := m.offer()
	if again := m.offer(); len(again) != len(first) {
		t.Fatal("Offer is not deterministic")
	} else {
		for i := range first {
			if first[i].ID != again[i].ID {
				t.Fatal("Offer is not deterministic")
			}
		}
	}
	fresh := newMachine(final, r.byID[r.root])
	n := len(m.entries())
	for i, e := range first[:n] {
		fresh.receive(e)
		if len(fresh.held) != 0 {
			t.Fatalf("entry %d of Offer arrived before an entry it had seen", i)
		}
	}
	for _, e := range m.entries() {
		if !holds(fresh, e.ID) {
			t.Fatalf("replay did not accept %s", e.ID)
		}
	}
	if !sameState(fresh.State(), m.State()) {
		t.Fatal("replay gave a different state")
	}
}

func TestHeldEntriesAndBranchesAreBounded(t *testing.T) {
	t.Parallel()
	r, h0 := threeAdmins(t)
	m := machineWith(r.entries(h0...))
	var res []Result
	for i := 0; i < maxHeld+3; i++ {
		e := newEntry(entry{Author: "A", Seq: 10, Prev: "missing", Kind: kAdd, Target: "T" + strconv.Itoa(i), Parents: []string{"missing", h0[0]}})
		res = append(res, m.receive(e)...)
	}
	dropped := 0
	for _, x := range res {
		if x.Disposition == Dropped && x.Reason == ReasonDroppedHeld {
			dropped++
		}
	}
	if dropped != 3 || len(m.held) != maxHeld {
		t.Fatalf("dropped %d, held %d", dropped, len(m.held))
	}
	lastB := r.last["B"]
	res = nil
	for i := 0; i < maxBranches+2; i++ {
		res = append(res, m.receive(newEntry(entry{Author: "B", Seq: lastB.Seq + 1, Prev: lastB.ID, Kind: kAdd, Target: "U" + strconv.Itoa(i), Parents: h0}))...)
	}
	n := map[Disposition]int{}
	for _, x := range res {
		n[x.Disposition]++
	}
	if n[Accepted] != 1 || n[Refused] != maxBranches-1 || n[Dropped] != 2 || len(m.Evidence()) != maxBranches-1 {
		t.Fatalf("got %v, evidence %d", n, len(m.Evidence()))
	}
}
