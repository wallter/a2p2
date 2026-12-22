package node

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
)

func badRecord(t *testing.T, r *core.VerifiedRecord) json.RawMessage {
	t.Helper()
	sig := r.Sig()
	sig[len(sig)/2] ^= 1
	e := map[string]string{"h": base64.StdEncoding.EncodeToString(r.Header()), "s": base64.StdEncoding.EncodeToString(sig)}
	if b := r.Body(); len(b) > 0 {
		e["b"] = base64.StdEncoding.EncodeToString(b)
	}
	out, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.ParseRecord(out); err != nil {
		t.Fatalf("the changed record does not parse: %v", err)
	}
	return out
}

func offering(room string, heads []string, entries, offer []json.RawMessage) *PullRequest {
	return &PullRequest{V: PullVersion, Room: room, Sum: sumOf(nil), Log: PullLog{Heads: heads, Entries: entries}, Offer: offer}
}

func TestAnotherRoomCanSendWhileSignaturesOfPeerDataAreChecked(t *testing.T) {
	const n = 5
	for _, what := range []string{"offer", "page", "request entries", "answer entries"} {
		t.Run(what, func(t *testing.T) {
			a, b, net, room, _, _ := pairWithClocks(t)
			other := a.create("other")
			heads, _ := a.r.rooms[room].logHeads()
			b.send(room, "bob", "held by b only")
			var recs, ents []json.RawMessage
			for range n {
				recs = append(recs, badRecord(t, b.records(room)[0]))
				ents = append(ents, flipSig(t, a.r.rooms[room].ents[heads[0]].Wire()))
			}
			checks, sent, bySends := 0, n, int64(0)
			a.m.testHook = func(p string) error {
				if p != "pull:check" {
					return nil
				}
				if checks++; !a.r.mu.TryLock() {
					t.Error("the rooms lock is held while a signature is checked")
					return nil
				}
				a.r.mu.Unlock()
				before, _ := core.VerifyCounts()
				a.send(other, "alice", fmt.Sprint("during check ", checks))
				after, _ := core.VerifyCounts()
				bySends += after - before
				return nil
			}
			net.tamper = func(from, _ string, resp *PullResponse) {
				if from != a.id || resp.Detail == nil {
					return
				}
				sent += n
				if what == "page" {
					resp.Page = recs
				} else {
					resp.Log.Entries = ents
				}
			}
			if what == "page" || what == "answer entries" {
				sent = 0
			}
			full, _ := core.VerifyCounts()
			var err error
			switch what {
			case "offer":
				_, err = a.x.Serve(context.Background(), b.id, offering(room, heads, nil, recs))
			case "request entries":
				_, err = a.x.Serve(context.Background(), b.id, offering(room, heads, ents, nil))
			default:
				_, err = a.pullFrom(room, b, PullOpts{})
			}
			after, _ := core.VerifyCounts()
			a.m.testHook = nil
			if err != nil {
				t.Fatal(err)
			}
			if sent == 0 || checks < sent {
				t.Fatalf("%d signatures checked outside the lock, want at least %d", checks, sent)
			}
			if got := int(after - full - bySends); got != sent {
				t.Fatalf("%d full checks for %d bad signatures: the rest ran inside", got, sent)
			}
			wantHeld := 0
			if what == "answer entries" {
				wantHeld = 1
			}
			if got := len(a.records(room)); got != wantHeld {
				t.Fatalf("%d records stored, want %d and none badly signed", got, wantHeld)
			}
			if got := len(a.records(other)); got != checks {
				t.Fatalf("%d of %d sends of the other room stored", got, checks)
			}
		})
	}
}

func TestWhatChangesWhileSignaturesAreCheckedIsDecidedByTheStateAfterwards(t *testing.T) {
	t.Parallel()
	during := func(a *pnode, f func()) {
		done := false
		a.m.testHook = func(p string) error {
			if p == "pull:check" && !done {
				done = true
				f()
			}
			return nil
		}
	}
	setup := func(t *testing.T) (a, b, c *pnode, room string, offer []json.RawMessage) {
		a, b, net, room, aclock, _ := pairWithClocks(t)
		c = newPNode(t, net, "c", newLNode(t, "c", aclock))
		c.pin(room, a.lnode)
		b.send(room, "bob", "from b")
		rec, err := core.NewRecord(c.key, core.RecordFields{Room: room, Epoch: "00000000000000c1", Seq: 1, Kind: core.KindMessage,
			Agent: "carol", Text: "from c", Created: *aclock})
		if err != nil {
			t.Fatal(err)
		}
		return a, b, c, room, []json.RawMessage{b.records(room)[0].Wire(), rec.Wire()}
	}
	t.Run("the peer is removed", func(t *testing.T) {
		t.Parallel()
		a, b, _, room, offer := setup(t)
		heads, _ := a.r.rooms[room].logHeads()
		during(a, func() { a.change(room, Change{Kind: core.EntryRemove, Target: b.id, Name: "bee"}) })
		if _, err := a.x.Serve(context.Background(), b.id, offering(room, heads, nil, offer)); !isNotMember(err) {
			t.Fatalf("a peer removed meanwhile: %v", err)
		}
		if got := a.records(room); len(got) != 0 {
			t.Fatalf("stored %d records of it", len(got))
		}
	})
	t.Run("an author is admitted", func(t *testing.T) {
		t.Parallel()
		a, b, c, room, offer := setup(t)
		heads, _ := a.r.rooms[room].logHeads()
		if _, err := a.x.Serve(context.Background(), b.id, offering(room, heads, nil, offer[1:])); err != nil || len(a.records(room)) != 0 {
			t.Fatalf("a record of a machine not admitted: %v, %d stored", err, len(a.records(room)))
		}
		during(a, func() { a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true}) })
		if _, err := a.x.Serve(context.Background(), b.id, offering(room, heads, nil, offer)); err != nil {
			t.Fatal(err)
		}
		if got := a.records(room); len(got) != 2 {
			t.Fatalf("stored %d records, want the one of the author admitted meanwhile too", len(got))
		}
	})
	t.Run("the room is left", func(t *testing.T) {
		t.Parallel()
		a, b, _, room, offer := setup(t)
		heads, _ := a.r.rooms[room].logHeads()
		during(a, func() {
			if err := a.r.Leave(context.Background(), room); err != nil {
				t.Error(err)
			}
		})
		if _, err := a.x.Serve(context.Background(), b.id, offering(room, heads, nil, offer)); !isNotMember(err) {
			t.Fatalf("a room left meanwhile: %v", err)
		}
	})
}

func TestACheckHoldsOnlyForTheKeyItWasMadeWith(t *testing.T) {
	t.Parallel()
	a, b, _, room, _, _ := pairWithClocks(t)
	b.send(room, "bob", "x")
	good := b.records(room)[0]
	rec, err := core.ParseRecord(good.Wire())
	if err != nil {
		t.Fatal(err)
	}
	c := checkedRecord{rec: rec, key: b.key.Public(), v: good}
	for name, k := range map[string]struct {
		key  *core.PublicKey
		want bool
	}{"same": {b.key.Public(), true}, "gone": {nil, false}, "another": {a.key.Public(), false}} {
		if _, ok := c.verified(func(string) *core.PublicKey { return k.key }); ok != k.want {
			t.Errorf("%s key: accepted %v, want %v", name, ok, k.want)
		}
	}
}

func TestEntriesRefusedBeforeTheLockAreCountedAsInsideIt(t *testing.T) {
	t.Parallel()
	a, b, net, room, aclock, _ := pairWithClocks(t)
	c := newPNode(t, net, "c", newLNode(t, "c", aclock))
	elsewhere := a.create("elsewhere")
	rl := a.r.rooms[room]
	heads, _ := rl.logHeads()
	entry := func(key *core.PrivateKey, f core.EntryFields) json.RawMessage {
		f.Room, f.Parents, f.Created = room, heads, *aclock
		e, err := core.NewEntry(key, f)
		if err != nil {
			t.Fatal(err)
		}
		return e.Wire()
	}
	addC := entry(a.key, core.EntryFields{Seq: rl.ents[heads[0]].Fields().Seq + 1, Prev: heads[0], Kind: core.EntryAdd,
		TargetKey: c.key.Public(), Name: "cee", History: true})
	byC := entry(c.key, core.EntryFields{Seq: 1, Kind: core.EntryRemove, Target: a.id})
	held := json.RawMessage(rl.ents[heads[0]].Wire())
	for name, es := range map[string][]json.RawMessage{
		"bad signature":               {flipSig(t, held), held},
		"does not parse":              {json.RawMessage(`{"h":1}`), held},
		"another room":                {a.r.rooms[elsewhere].ents[a.r.rooms[elsewhere].createID].Wire()},
		"key only in a refused entry": {flipSig(t, addC), byC},
		"no key at all":               {byC},
	} {
		inside, err := b.r.Receive(context.Background(), room, 0, rawWires(es)...)
		if err != nil {
			t.Fatal(name, err)
		}
		want := 0
		for _, x := range inside {
			if x.Disposition == members.Invalid {
				want++
			}
		}
		ch, err := b.x.check(context.Background(), room, a.id, es, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		res, err := b.r.Receive(context.Background(), room, 0, ch.entries...)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := ch.refusedOf(res); got != want {
			t.Errorf("%s: %d refused, want %d", name, got, want)
		}
	}
}

func rawWires(xs []json.RawMessage) [][]byte {
	out := make([][]byte, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}
