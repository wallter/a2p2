package node

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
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

func offering(room string, heads []string, entries, offer []json.RawMessage) *wire.PullRequest {
	return &wire.PullRequest{V: wire.PullVersion, Room: room, Sum: wire.Sum(nil), Log: wire.PullLog{Heads: heads, Entries: entries}, Offer: offer}
}

func TestAnotherRoomCanSendWhileSignaturesOfPeerDataAreChecked(t *testing.T) {
	const n = 5
	for _, what := range []string{"offer", "page", "request entries", "answer entries"} {
		t.Run(what, func(t *testing.T) {
			a, b, net, room, _, _ := pairWithClocks(t)
			a.x.helpers = &verifyHelpers{} // the checks made during a send are counted apart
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
			net.tamper = func(from, _ string, resp *wire.PullResponse) {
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
	e := entryWith(t, b.key, room, *b.clock, core.EntryFields{Seq: 1, Parents: []string{a.r.rooms[room].createID}, Kind: core.EntryRemove, Target: a.id})
	ve, err := e.Verified(func(string) *core.PublicKey { return b.key.Public() })
	if err != nil {
		t.Fatal(err)
	}
	ce := checkedEntry{e: e, key: b.key.Public(), v: ve}
	for name, k := range map[string]struct {
		key  *core.PublicKey
		want bool
	}{"same": {b.key.Public(), true}, "gone": {nil, false}, "another": {a.key.Public(), false}} {
		if _, ok := c.verified(func(string) *core.PublicKey { return k.key }); ok != k.want {
			t.Errorf("%s key: accepted %v, want %v", name, ok, k.want)
		}
		if _, err := ce.verified(func(string) *core.PublicKey { return k.key }); (err == nil) != k.want {
			t.Errorf("%s key: entry accepted: %v, want %v", name, err, k.want)
		}
	}
}

func TestTheOfferOfAMachineThatIsNotAMemberIsNotLookedAtBeforeTheLock(t *testing.T) {
	t.Parallel()
	a, b, net, room, aclock, _ := pairWithClocks(t)
	c := newPNode(t, net, "c", newLNode(t, "c", aclock))
	b.send(room, "bob", "x")
	offer := []json.RawMessage{b.records(room)[0].Wire()}
	heads, _ := a.r.rooms[room].logHeads()
	entries := []json.RawMessage{a.r.rooms[room].ents[heads[0]].Wire()}
	checks := 0
	a.m.testHook = func(p string) error {
		if p == "pull:check" {
			checks++
		}
		return nil
	}
	parsed := 0
	_, err := a.x.check(context.Background(), room, c.id, entries, func() []checkedRecord { parsed++; return parseRecords(offer) })
	if err != nil || parsed != 0 || checks != 1 {
		t.Fatalf("%d offers parsed, %d signatures checked, %v; want none and the entry's", parsed, checks, err)
	}
	if _, err := a.x.Serve(context.Background(), c.id, offering(room, heads, entries, offer)); !isNotMember(err) || len(a.records(room)) != 0 {
		t.Fatalf("a stranger's offer: %v, %d stored", err, len(a.records(room)))
	}

	grant := func() []json.RawMessage {
		a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
		ws, err := a.r.Offer(room)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]json.RawMessage, len(ws))
		for i, w := range ws {
			out[i] = w
		}
		return out
	}()
	bh, _ := b.r.rooms[room].logHeads()
	d := newPNode(t, net, "d", newLNode(t, "d", aclock))
	d.pin(room, a.lnode)
	d.pull(room, b.lnode)
	if _, err := d.x.Serve(context.Background(), c.id, offering(room, bh, grant, offer)); err != nil {
		t.Fatal(err)
	}
	if got := d.records(room); len(got) != 1 {
		t.Fatalf("stored %d records of a machine its own entries admit, want 1", len(got))
	}
}
