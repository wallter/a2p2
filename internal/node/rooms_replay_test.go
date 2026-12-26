package node

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func signAt(t *testing.T, key *core.PrivateKey, room string, seq int64, prev string, parents []string, target int, at time.Time) *core.Entry {
	t.Helper()
	e, err := core.NewEntry(key, core.EntryFields{Room: room, Seq: seq, Prev: prev, Parents: parents,
		Kind: core.EntryAdd, Target: fakeNode(target), TargetKey: testKeys(fakeNode(target)), Name: "x", Created: at})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func signStranger(t *testing.T, key *core.PrivateKey, room string, seq int64, prev string, parents []string, at time.Time) *core.Entry {
	t.Helper()
	e, err := core.NewEntry(key, core.EntryFields{Room: room, Seq: seq, Prev: prev, Parents: parents,
		Kind: core.EntryAdd, Target: key.NodeID(), TargetKey: key.Public(), Name: "x", Created: at})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func keyOf(name string) *core.PrivateKey {
	seed := sha256.Sum256([]byte("security a2 " + name))
	return derive(seed[:])
}

func TestASettledForkWhoseDependantIsDroppedStillReplays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	addD := a.change(room, Change{Kind: core.EntryAdd, Target: fakeNode(900), Name: "dee"})
	b.pull(room, a)
	forkWire := signFork(t, a, room, addD.Entry, fakeNode(901))
	fork, err := core.ParseEntry(forkWire)
	if err != nil {
		t.Fatal(err)
	}
	ff := fork.Fields()

	missing := signAt(t, keyOf("absent"), room, 1, "", []string{b.r.rooms[room].createID}, 902, *clock)
	p := signAt(t, a.key, room, ff.Seq+1, fork.ID(), []string{fork.ID(), missing.ID()}, 903, *clock)
	d := signAt(t, a.key, room, ff.Seq+2, p.ID(), []string{p.ID()}, 904, *clock)
	res, err := b.r.Receive(ctx, room, 0, forkWire, p.Wire(), d.Wire())
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range res {
		if x.Disposition != members.Refused {
			t.Fatalf("entry %d: %+v", i, x)
		}
	}

	if got := b.change(room, Change{Kind: core.EntryRemove, Target: a.id}); got.Effect != EffectApplied {
		t.Fatalf("settling removal: %+v", got)
	}

	var wires [][]byte
	for i := 0; i < 1100; i++ {
		wires = append(wires, signStranger(t, keyOf(fmt.Sprint("stranger ", i)), room, 1, "", []string{missing.ID()}, *clock).Wire())
	}
	for i := 0; i < len(wires); i += 100 {
		if _, err := b.r.Receive(ctx, room, 0, wires[i:min(i+100, len(wires))]...); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() map[string]string {
		rows, err := b.st.Log(ctx, room)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, row := range rows {
			out[row.ID] = row.State
		}
		return out
	}
	before := stored()
	if before[fork.ID()] != string(members.Accepted) {
		t.Fatalf("the fork's branch after settling: %q", before[fork.ID()])
	}

	if x, ok := before[d.ID()]; ok && x == string(members.Refused) {
		t.Fatalf("d kept refused although p was dropped: p %q", before[p.ID()])
	}
	st := b.state(room)
	b.restart()
	if q := b.r.Quarantined(); len(q) != 0 {
		t.Fatalf("set aside after a restart: %+v", q)
	}
	sameState(t, "after a restart", st, b.state(room))
	if after := stored(); len(after) != len(before) {
		t.Fatalf("rows after a restart: %d, were %d", len(after), len(before))
	}

	if _, err := b.r.Receive(ctx, room, 0, p.Wire(), d.Wire()); err != nil {
		t.Fatal(err)
	}
	b.restart()
	if q := b.r.Quarantined(); len(q) != 0 {
		t.Fatalf("set aside after p and d came again: %+v", q)
	}
}

func TestAHeldFloodWithoutAForkReplaysAsDecided(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	missing := signAt(t, keyOf("absent"), room, 1, "", []string{b.r.rooms[room].createID}, 902, *clock)
	var wires [][]byte
	for i := 0; i < 1100; i++ {
		wires = append(wires, signStranger(t, keyOf(fmt.Sprint("stranger ", i)), room, 1, "", []string{missing.ID()}, *clock).Wire())
	}
	for i := 0; i < len(wires); i += 100 {
		if _, err := b.r.Receive(ctx, room, 0, wires[i:min(i+100, len(wires))]...); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := b.st.Log(ctx, room)
	if err != nil {
		t.Fatal(err)
	}
	held, heldBytes := 0, 0
	for _, row := range rows {
		if row.State == string(members.Held) {
			held++
			heldBytes += len(row.Header) + len(row.Sig)
		}
	}

	if held == 0 || held > 1024 || heldBytes > 4<<20 || (held < 1024 && heldBytes < 4<<20-8<<10) {
		t.Fatalf("held: %d entries, %d bytes", held, heldBytes)
	}
	got := b.change(room, Change{Kind: core.EntryAdd, Target: fakeNode(1), Name: "x"})
	if got.Effect != EffectApplied {
		t.Fatalf("add: %+v", got)
	}
	st := b.state(room)
	b.restart()
	if q := b.r.Quarantined(); len(q) != 0 {
		t.Fatalf("set aside: %+v", q)
	}
	sameState(t, "after a restart", st, b.state(room))
}

func TestRandomIngressAlwaysReplays(t *testing.T) {
	t.Parallel()

	for _, seed := range []uint64{1, 8} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			randomIngress(t, seed)
		})
	}
}

func randomIngress(t *testing.T, seed uint64) {
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(seed, 7))
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdmin, Target: b.id, Name: "bee", History: true})
	b.pin(room, a)
	b.pull(room, a)
	addD := a.change(room, Change{Kind: core.EntryAdd, Target: fakeNode(900), Name: "dee"})
	b.pull(room, a)
	forkWire := signFork(t, a, room, addD.Entry, fakeNode(901))
	fork, err := core.ParseEntry(forkWire)
	if err != nil {
		t.Fatal(err)
	}
	k := fork.Fields().Seq
	create := b.r.rooms[room].createID

	at := map[int64][]string{k: {addD.Entry, fork.ID()}}
	var absent []string
	for i := 0; i < 4; i++ {
		absent = append(absent, signAt(t, keyOf(fmt.Sprint("absent ", seed, i)), room, 1, "", []string{create}, 950+i, *clock).ID())
	}
	known := []string{create, addD.Entry, fork.ID()}
	pending := [][]byte{forkWire}
	target := 2000
	for seq := k + 1; seq < k+12; seq++ {
		for n := 0; n < 1+rng.IntN(2); n++ {
			prev := at[seq-1][rng.IntN(len(at[seq-1]))]
			parents := []string{prev}
			if rng.IntN(2) == 0 {
				parents = append(parents, absent[rng.IntN(len(absent))])
			}
			if rng.IntN(2) == 0 {
				parents = append(parents, known[rng.IntN(len(known))])
			}
			target++
			e := signAt(t, a.key, room, seq, prev, slices.Compact(slices.Sorted(slices.Values(parents))), target, *clock)
			at[seq] = append(at[seq], e.ID())
			known = append(known, e.ID())
			pending = append(pending, e.Wire())
		}
	}

	rng.Shuffle(len(pending), func(i, j int) { pending[i], pending[j] = pending[j], pending[i] })
	ofA := len(pending) - rng.IntN(4)
	for i := 0; i < 1060; i++ {
		pending = append(pending, signStranger(t, keyOf(fmt.Sprint("stranger ", seed, i)), room, 1, "",
			[]string{absent[rng.IntN(len(absent))]}, *clock).Wire())
	}
	rest := pending[ofA:]
	rng.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	settleAt := rng.IntN(ofA + 20)
	settled := false
	check := func(when string) {
		t.Helper()
		st := b.state(room)
		rows, err := b.st.Log(ctx, room)
		if err != nil {
			t.Fatal(err)
		}
		b.restart()
		if q := b.r.Quarantined(); len(q) != 0 {
			t.Fatalf("%s: set aside: %+v", when, q)
		}
		sameState(t, when, st, b.state(room))
		after, err := b.st.Log(ctx, room)
		if err != nil || len(after) != len(rows) {
			t.Fatalf("%s: %d rows, were %d (%v)", when, len(after), len(rows), err)
		}
	}
	for i := 0; i < len(pending); {
		n := 1 + rng.IntN(150)
		if !settled && i+n > settleAt {
			q := b.propose(room, Change{Kind: core.EntryRemove, Target: a.id})

			if c, err := b.r.Confirm(ctx, q.ID, true, ConfirmOpts{NotCaughtUpOK: true}); err != nil || c.State != store.RequestApproved {
				t.Fatalf("settling removal: %+v %v", c, err)
			}
			settled = true
			check("after the settling removal")
		}
		if _, err := b.r.Receive(ctx, room, 0, pending[i:min(i+n, len(pending))]...); err != nil {
			t.Fatal(err)
		}
		i += n
		check(fmt.Sprint("after ", i, " entries"))
	}

	rng.Shuffle(len(pending), func(i, j int) { pending[i], pending[j] = pending[j], pending[i] })
	for i := 0; i < len(pending); i += 200 {
		if _, err := b.r.Receive(ctx, room, 0, pending[i:min(i+200, len(pending))]...); err != nil {
			t.Fatal(err)
		}
	}
	check("after everything again")
}
