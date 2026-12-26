package node

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type entryTwins struct {
	t                     *testing.T
	room                  string
	peer                  string
	plain, ahead, applied *pnode
}

func newEntryTwins(t *testing.T, a *lnode, room string) *entryTwins {
	t.Helper()
	tw := &entryTwins{t: t, room: room, peer: a.id}
	for _, p := range []**pnode{&tw.plain, &tw.ahead, &tw.applied} {
		*p = newPNode(t, newMemNet(), "b", newLNode(t, "b", a.clock))
		(*p).pin(room, a)
		(*p).lnode.pull(room, a)
	}
	return tw
}

func (tw *entryTwins) check(wires []json.RawMessage) checkedPull {
	tw.t.Helper()
	c, err := tw.ahead.x.check(context.Background(), tw.room, tw.peer, wires, func() []checkedRecord { return nil })
	if err != nil {
		tw.t.Fatal(err)
	}
	return c
}

func (tw *entryTwins) rows(n *pnode) []store.LogRow {
	rows := logRows(tw.t, n.lnode, tw.room)
	for i := range rows {
		rows[i].Arrival = 0
	}
	return rows
}

func (tw *entryTwins) apply(what string, wires []json.RawMessage, c checkedPull) []EntryResult {
	t, ctx := tw.t, context.Background()
	t.Helper()
	raw := make([][]byte, len(wires))
	for i, w := range wires {
		raw[i] = w
	}
	want, err := tw.plain.r.Receive(ctx, tw.room, 0, raw...)
	if err != nil {
		t.Fatal(what, err)
	}
	r := tw.ahead.r
	r.mu.Lock()
	got, err := r.ingestChecked(ctx, r.rooms[tw.room], 0, c.entries, nil, nil)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(what, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: checked ahead %+v\nwant %+v", what, got, want)
	}
	refused := 0
	for _, x := range want {
		if x.Disposition == members.Invalid {
			refused++
		}
	}
	x := tw.applied.x
	gen, err := tw.applied.r.Gen(tw.room)
	if err != nil {
		t.Fatal(err)
	}
	resp := &wire.PullResponse{V: wire.PullVersion, Log: wire.PullLog{Entries: wires}}
	a, err := x.apply(ctx, tw.room, tw.peer, gen, prepared{req: &wire.PullRequest{}, order: x.next(), at: *tw.applied.clock}, resp)
	if err != nil || a.refused != refused {
		t.Fatalf("%s: a pull counts %d refused (%v), want %d", what, a.refused, err, refused)
	}
	rows := tw.rows(tw.plain)
	for name, n := range map[string]*pnode{"checked ahead": tw.ahead, "pulled": tw.applied} {
		if have := tw.rows(n); !reflect.DeepEqual(have, rows) {
			t.Fatalf("%s: %s stores %d rows, want %d, or others", what, name, len(have), len(rows))
		}
		if !reflect.DeepEqual(n.state(tw.room), tw.plain.state(tw.room)) {
			t.Fatalf("%s: %s has another membership", what, name)
		}
	}
	return want
}

func entryWith(t *testing.T, key *core.PrivateKey, room string, at time.Time, f core.EntryFields) *core.Entry {
	t.Helper()
	f.Room, f.Created = room, at
	e, err := core.NewEntry(key, f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAKeyChainThroughARefusedEntryAtTheLimitOfInvalidEntriesIsDecidedAsWithoutTheCheckAhead(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, m := newLNode(t, "a", clock), newLNode(t, "m", clock)
	kb, kc := newLNode(t, "kb", clock), newLNode(t, "kc", clock)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: m.id, Name: "em"})
	a.change(room, Change{Kind: core.EntryAdd, Target: newLNode(t, "b", clock).id, Name: "bee"})
	tw := newEntryTwins(t, a, room)
	root := a.r.rooms[room].createID
	add := func(by, target *lnode, seq int64, name string) *core.Entry {
		prev := ""
		if seq > 1 {
			prev = root
		}
		return entryWith(t, by.key, room, *clock, core.EntryFields{Seq: seq, Prev: prev, Parents: []string{root}, Kind: core.EntryAdd,
			TargetKey: target.key.Public(), Name: name})
	}
	var fill []json.RawMessage
	for i := range MaxInvalidKept - 1 {
		fill = append(fill, add(m, a, 1, fmt.Sprint("x", i)).Wire())
	}
	tw.apply("filling", fill, tw.check(fill))
	if n := rowsByState(t, tw.plain.lnode, room)[string(members.Invalid)]; n != MaxInvalidKept-1 {
		t.Fatalf("%d invalid entries kept, want one below the limit", n)
	}
	last := add(m, a, 1, "last")
	batch := []json.RawMessage{flipSig(t, add(a, kb, 9, "kb").Wire()), add(kb, kc, 1, "kc").Wire(), add(kc, a, 1, "a").Wire(), last.Wire()}
	res := tw.apply("the chain", batch, tw.check(batch))
	if x := res[3]; x.Disposition != members.Dropped || x.Reason != ReasonOverLimit {
		t.Fatalf("the last entry: %+v; the case shows nothing unless it is over the limit", x)
	}
}

func TestRandomBatchesOfEntriesAreDecidedTheSameWithAndWithoutTheCheckAhead(t *testing.T) {
	t.Parallel()
	seen := map[string]int{}
	for seed := range uint64(12) {
		rnd := rand.New(rand.NewPCG(seed, 7))
		clock := lclock()
		a := newLNode(t, "a", clock)
		var who []*lnode
		for i := range 4 {
			who = append(who, newLNode(t, fmt.Sprint("k", i), clock))
		}
		room, other := a.create("team"), a.create("other")
		a.change(room, Change{Kind: core.EntryAdd, Target: newLNode(t, "b", clock).id, Name: "bee"})
		tw := newEntryTwins(t, a, room)
		pool := []json.RawMessage{json.RawMessage(`{"h":1}`), a.r.rooms[other].ents[a.r.rooms[other].createID].Wire(),
			entryWith(t, who[0].key, room, *clock, core.EntryFields{Seq: 1, Kind: core.EntryCreate, Label: "again"}).Wire()}
		a.change(room, Change{Kind: core.EntryAdmin, Target: who[0].id, Name: "k0"})
		a.change(room, Change{Kind: core.EntryAdd, Target: who[1].id, Name: "k1"})
		made := []*core.Entry{}
		for _, v := range a.r.rooms[room].ents {
			made = append(made, mustEntry(t, v.Wire()))
		}
		slices.SortFunc(made, func(x, y *core.Entry) int { return strings.Compare(x.ID(), y.ID()) })
		tips := map[string]*core.Entry{}
		for i := range 24 {
			by, target := who[rnd.IntN(len(who))], who[rnd.IntN(len(who))]
			f := core.EntryFields{Seq: 1, Kind: core.EntryAdd, TargetKey: target.key.Public(), Name: fmt.Sprint("n", i),
				Parents: []string{made[rnd.IntN(len(made))].ID()}}
			if tip := tips[by.id]; tip != nil && rnd.IntN(3) > 0 {
				f.Seq, f.Prev = tip.Fields().Seq+1, tip.ID()
				f.Parents = []string{tip.ID()}
			}
			if rnd.IntN(3) == 0 {
				f.Kind = core.EntryAdmin
			}
			e := entryWith(t, by.key, room, *clock, f)
			made, tips[by.id] = append(made, e), e
		}
		for _, e := range made {
			pool = append(pool, e.Wire(), flipSig(t, e.Wire()))
		}
		pick := func() []json.RawMessage {
			var out []json.RawMessage
			for range 1 + rnd.IntN(8) {
				out = append(out, pool[rnd.IntN(len(pool))])
			}
			return out
		}
		next := pick()
		ahead := tw.check(next)
		for i := range 15 {
			wires, c := next, ahead
			next = pick()
			early := rnd.IntN(2) == 0
			if early {
				ahead = tw.check(next)
			}
			for _, x := range tw.apply(fmt.Sprintf("seed %d batch %d", seed, i), wires, c) {
				seen[string(x.Disposition)+" "+x.Reason]++
			}
			if !early {
				ahead = tw.check(next)
			}
		}
	}
	for _, want := range []string{"accepted ", "invalid " + core.CodeBadSignature, "invalid " + core.CodeWrongRoom, "invalid " + core.CodeSecondCreate,
		"invalid " + core.CodeUnknownKey, "dropped " + core.CodeUnknownKey} {
		if seen[want] == 0 {
			t.Errorf("no entry came out %q: %v", want, seen)
		}
	}
}

func mustEntry(t *testing.T, w []byte) *core.Entry {
	t.Helper()
	e, err := core.ParseEntry(w)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
