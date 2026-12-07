package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// A batch never keeps an entry whose author's key the log it leaves would
// not carry. Here the only entry carrying n's key is n's create entry of
// another room, refused wrong_room in the same batch as an add n signed in
// this room. The add is deferred (dropped, unknown_key), not kept; the
// room reopens available, and once n's grant arrives the add is accepted.
//
// Requirements: G1; DESIGN section 5 (a start decides the stored log as before)
func TestAnEntryWhoseOnlyKeySourceIsRefusedInItsBatchIsDeferredAndTheRoomReopens(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, n, obs := newLNode(t, "a", clock), newLNode(t, "n", clock), newLNode(t, "obs", clock)
	c := newLNode(t, "c", clock)
	room := a.create("team")
	obs.pin(room, a)
	obs.pull(room, a)
	a.change(room, Change{Kind: core.EntryAdmin, Target: n.id, Name: "enn", History: true})
	n.pin(room, a)
	n.pull(room, a)
	n.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	var add []byte
	for id, v := range n.r.rooms[room].ents {
		if v.Author() == n.id && v.Fields().Kind == core.EntryAdd {
			add = n.r.rooms[room].ents[id].Wire()
		}
	}
	other := n.create("own")
	carrier := n.r.rooms[other].ents[n.r.rooms[other].createID].Wire()

	res, err := obs.r.Receive(ctx, room, 0, carrier, add)
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Disposition != members.Invalid || res[0].Reason != CodeWrongRoom {
		t.Fatalf("carrier: %+v", res[0])
	}
	if res[1].Disposition != members.Dropped || res[1].Reason != core.CodeUnknownKey {
		t.Fatalf("add without its key: %+v", res[1])
	}
	if _, kept := obs.r.rooms[room].state[res[1].ID]; kept {
		t.Fatal("the add was kept without its key")
	}
	obs.restart()
	if obs.r.isQuarantined(room) || obs.r.rooms[room] == nil {
		t.Fatal("the room was set aside on reopening")
	}
	obs.pull(room, a) // n's grant, carrying its key
	res, err = obs.r.Receive(ctx, room, 0, add)
	if err != nil || res[0].Disposition != members.Accepted {
		t.Fatalf("the add once its key is held: %+v %v", res, err)
	}
	obs.restart()
	if obs.r.isQuarantined(room) || obs.r.rooms[room].state[res[0].ID].State != store.LogAccepted {
		t.Fatal("the accepted add did not survive a restart")
	}
}

// keylessSetup: obs holds a's room before n's grant; it returns n's add
// in the room (its key only in that grant) and n's create entry of
// another room (carrying n's key, wrong_room here).
func keylessSetup(t *testing.T) (a, obs *lnode, room string, add, carrier []byte) {
	t.Helper()
	clock := lclock()
	a, n, c := newLNode(t, "a", clock), newLNode(t, "n", clock), newLNode(t, "c", clock)
	obs = newLNode(t, "obs", clock)
	room = a.create("team")
	obs.pin(room, a)
	obs.pull(room, a)
	a.change(room, Change{Kind: core.EntryAdmin, Target: n.id, Name: "enn", History: true})
	n.pin(room, a)
	n.pull(room, a)
	n.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	for _, v := range n.r.rooms[room].ents {
		if v.Author() == n.id && v.Fields().Kind == core.EntryAdd {
			add = v.Wire()
		}
	}
	other := n.create("own")
	return a, obs, room, add, n.r.rooms[other].ents[n.r.rooms[other].createID].Wire()
}

// A small batch (as a stranger's request may carry) whose only fresh
// entry has no key anywhere, its carrier refused on arrival, is answered
// without deciding anything: no replay of the room under the rooms lock,
// the room's machine untouched, nothing written.
//
// Requirements: G1; F3
func TestABatchOfOnlyKeylessEntriesIsRefusedWithoutAReplay(t *testing.T) {
	_, obs, room, add, carrier := keylessSetup(t)
	mach, changes := obs.r.rooms[room].mach, obs.st.Changes()
	res, err := obs.r.Receive(context.Background(), room, 0, carrier, add)
	if err != nil || res[1].Disposition != members.Dropped || res[1].Reason != core.CodeUnknownKey {
		t.Fatalf("%+v %v", res, err)
	}
	if obs.r.rooms[room].mach != mach {
		t.Fatal("the room was replayed for a batch that could keep nothing")
	}
	if obs.st.Changes() != changes {
		t.Fatal("a batch that could keep nothing wrote")
	}
}

// A stored held grant carries the only copy of n's key, and n's entry
// waiting for it is stored too. A later batch evicts the grant (the held
// bound drops the oldest); the entry it carried the key for leaves with it
// (dropped, unknown_key), so the room reopens available.
//
// Requirements: G1; DESIGN section 5 (a start decides the stored log as before)
func TestEvictingTheStoredCarrierOfAnAuthorsOnlyKeyDropsItsEntryAndTheRoomReopens(t *testing.T) {
	ctx := context.Background()
	clock := lclock()
	a, n, obs := newLNode(t, "a", clock), newLNode(t, "n", clock), newLNode(t, "obs", clock)
	room := a.create("team")
	obs.pin(room, a)
	obs.pull(room, a)
	sign := func(key *core.PrivateKey, f core.EntryFields) *core.Entry {
		t.Helper()
		f.Room, f.Created = room, *clock
		e, err := core.NewEntry(key, f)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	missing := func(i int) string { return fmt.Sprintf("%064x", 0xfeed0000+i) }
	// a's grant of n waits for an entry obs never got: held, stored.
	grant := sign(a.key, core.EntryFields{Seq: 2, Prev: missing(0), Parents: []string{missing(0)},
		Kind: core.EntryAdmin, Target: n.id, TargetKey: n.key.Public(), Name: "enn", History: true})
	// n's add waits for the grant: held, stored, its key only in the grant.
	add := sign(n.key, core.EntryFields{Seq: 1, Parents: []string{grant.ID()}, Kind: core.EntryAdd,
		Target: junkNode(1), TargetKey: derive([]byte("junk node 1")).Public(), Name: "j", History: true})
	for _, w := range [][]byte{grant.Wire(), add.Wire()} {
		res, err := obs.r.Receive(ctx, room, 0, w)
		if err != nil || res[0].Disposition != members.Held {
			t.Fatalf("held: %+v %v", res, err)
		}
	}
	// More held entries by a, until the held bytes (header and signature
	// of each) are just past the bound of 4 MiB: the oldest, the grant, is
	// dropped, and nothing else (a's entries are smaller than the grant,
	// which carries a key).
	held := 0
	for _, e := range []*core.Entry{grant, add} {
		v, err := e.Verified(core.KeySet{a.key.Public().NodeID(): a.key.Public(), n.id: n.key.Public()}.Lookup)
		if err != nil {
			t.Fatal(err)
		}
		held += len(v.Header()) + len(v.Sig())
	}
	var flood [][]byte
	for i := 1; held <= 4<<20; i++ {
		e := sign(a.key, core.EntryFields{Seq: int64(10 + i), Prev: missing(i),
			Parents: []string{missing(i)}, Kind: core.EntryRemove, Target: junkNode(2)})
		v, err := e.Verified(core.KeySet{a.key.Public().NodeID(): a.key.Public()}.Lookup)
		if err != nil {
			t.Fatal(err)
		}
		held += len(v.Header()) + len(v.Sig())
		flood = append(flood, e.Wire())
	}
	if _, err := obs.r.Receive(ctx, room, 0, flood...); err != nil {
		t.Fatal(err)
	}
	st := obs.r.rooms[room].state
	if _, ok := st[grant.ID()]; ok {
		t.Fatal("the grant was not evicted; the test needs it gone")
	}
	if _, ok := st[add.ID()]; ok {
		t.Fatal("n's add was kept without the only entry carrying its key")
	}
	obs.restart()
	if obs.r.isQuarantined(room) || obs.r.rooms[room] == nil {
		t.Fatal("the room was set aside on reopening")
	}
	if _, err := obs.st.Log(ctx, room); err != nil {
		t.Fatal(err)
	}
}

// newAuthorRoom: a admits c, then n; n pins and pulls, registers and
// sends one message, which a takes. c has not heard of n.
func newAuthorRoom(t *testing.T) (a, c, n *pnode, room string) {
	clock := lclock()
	net := newMemNet()
	a = newPNode(t, net, "a", newLNode(t, "a", clock))
	c = newPNode(t, net, "c", newLNode(t, "c", clock))
	n = newPNode(t, net, "n", newLNode(t, "n", clock))
	room = a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.register("carl")
	c.mustPull(room, a, PullOpts{})
	a.change(room, Change{Kind: core.EntryAdd, Target: n.id, Name: "enn", History: true})
	n.pin(room, a.lnode)
	n.mustPull(room, a, PullOpts{})
	n.register("nina")
	n.send(room, "nina", "first from n")
	return a, c, n, room
}

func noUnknownKey(t *testing.T, p *pnode, room string) {
	t.Helper()
	rs, err := p.st.Refusals(context.Background(), room)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Reason == core.CodeUnknownKey {
			t.Fatalf("%s refused a record unknown_key: %+v", p.name, r)
		}
	}
}

// grantOf is the wire of the entry of room, as a holds it, that admits n.
func grantOf(t *testing.T, a *pnode, room, n string) json.RawMessage {
	t.Helper()
	for _, v := range a.r.rooms[room].ents {
		if f := v.Fields(); f.Kind == core.EntryAdd && f.Target == n {
			return json.RawMessage(v.Wire())
		}
	}
	t.Fatal("no grant")
	return nil
}

// firstRecordWire is the wire of n's first record of room.
func firstRecordWire(t *testing.T, n *pnode, room string) json.RawMessage {
	t.Helper()
	for _, v := range n.records(room) {
		if v.Author() == n.id {
			return json.RawMessage(v.Wire())
		}
	}
	t.Fatal("no record")
	return nil
}

// A new author's grant and first record arriving in one response are
// committed together, on the page that carries them: the record verifies
// under the key the staged grant carries. A requester asks detail only of
// authors it admits, so the request and response are built here, with n
// in both details, checked by checkResponse, then applied.
//
// Requirements: G1; R4
func TestANewAuthorsGrantAndFirstRecordInOneResponseCommitOnTheFirstPull(t *testing.T) {
	a, c, n, room := newAuthorRoom(t)
	grant, gid := grantOf(t, a, room, n.id), ""
	for id, v := range a.r.rooms[room].ents {
		if bytes.Equal(v.Wire(), grant) {
			gid = id
		}
	}
	// The request asks detail of n (c holds nothing of it), and the
	// response gives n's detail with its page, as checkResponse requires.
	own, err := n.x.ownSummary(context.Background(), room, n.r.rooms[room].gen)
	if err != nil {
		t.Fatal(err)
	}
	p := prepared{req: &PullRequest{V: PullVersion, Room: room, Snap: strings.Repeat("0", core.HashHexLen),
		Detail: map[string][]store.StreamDetail{n.id: {}}}, at: *c.clock, order: c.x.next()}
	resp := &PullResponse{V: PullVersion, Log: PullLog{Heads: []string{gid}, Entries: []json.RawMessage{grant}},
		Detail: map[string][]store.StreamDetail{n.id: own.detailOf(n.id)},
		Page:   []json.RawMessage{firstRecordWire(t, n, room)}}
	if err := checkResponse(resp, p.req); err != nil {
		t.Fatalf("the fixture is not a response the pull path accepts: %v", err)
	}
	got, err := c.x.apply(context.Background(), room, a.id, c.r.rooms[room].gen, p, resp)
	if err != nil {
		t.Fatal(err)
	}
	if got.stored != 1 {
		t.Fatalf("stored %d, want n's record: %+v", got.stored, got)
	}
	noUnknownKey(t, c, room)
	if es := c.inbox(room, "carl"); len(es) != 1 || es[0].Text != "first from n" {
		t.Fatalf("carl: %+v", es)
	}
}

// A new author's grant and first record arriving in one offer are
// committed together when the offer is served: the record verifies under
// the key the staged grant carries.
//
// Requirements: G1; R3
func TestANewAuthorsGrantAndFirstRecordInOneOfferCommitOnTheFirstExchange(t *testing.T) {
	a, c, n, room := newAuthorRoom(t)
	grant := grantOf(t, a, room, n.id)
	var gid string
	for id, v := range a.r.rooms[room].ents {
		if bytes.Equal(v.Wire(), grant) {
			gid = id
		}
	}
	q := &PullRequest{V: PullVersion, Room: room, Sum: strings.Repeat("0", core.HashHexLen),
		Log:   PullLog{Heads: []string{gid}, Entries: []json.RawMessage{grant}},
		Offer: []json.RawMessage{firstRecordWire(t, n, room)}}
	if _, err := c.x.Serve(context.Background(), n.id, q); err != nil {
		t.Fatal(err)
	}
	noUnknownKey(t, c, room)
	if es := c.inbox(room, "carl"); len(es) != 1 || es[0].Text != "first from n" {
		t.Fatalf("carl: %+v", es)
	}
}

// strangerEntry is an add in room signed by a machine the room's log has
// not heard of, and that machine's create entry of another room: sent
// together, the create carries the key (so the add verifies) but is
// refused wrong_room, so the add is keyless.
func strangerEntry(t *testing.T, room string, clock *time.Time, parent string) (add, carrier []byte) {
	t.Helper()
	z := derive([]byte("keyless stranger"))
	e, err := core.NewEntry(z, core.EntryFields{Room: room, Seq: 1, Parents: []string{parent}, Kind: core.EntryAdd,
		Target: junkNode(7), TargetKey: derive([]byte("junk node 7")).Public(), Name: "z", History: true, Created: *clock})
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.NewEntry(z, core.EntryFields{Room: "r_" + strings.Repeat("7", 32), Seq: 1, Kind: core.EntryCreate,
		Label: "z", Created: *clock})
	if err != nil {
		t.Fatal(err)
	}
	return e.Wire(), c.Wire()
}

// A member's request carries a log batch of only keyless entries and a
// valid record offer: served through Exchange.Serve, the offer commits
// and the room log is unchanged.
//
// Requirements: G1; D2
func TestAMembersOfferCommitsBesideAnAllKeylessLogBatch(t *testing.T) {
	a, _, n, room := newAuthorRoom(t)
	rows := a.logRows(room)
	gid := ""
	for id, v := range a.r.rooms[room].ents {
		if v.Fields().Kind == core.EntryAdd && v.Fields().Target == n.id {
			gid = id
		}
	}
	add, carrier := strangerEntry(t, room, a.clock, gid)
	q := &PullRequest{V: PullVersion, Room: room, Sum: strings.Repeat("0", core.HashHexLen),
		Log:   PullLog{Heads: []string{gid}, Entries: []json.RawMessage{carrier, add}},
		Offer: []json.RawMessage{firstRecordWire(t, n, room)}}
	for _, r := range a.records(room) {
		if r.Author() == n.id {
			t.Fatal("the test needs a to lack n's record")
		}
	}
	if _, err := a.x.Serve(context.Background(), n.id, q); err != nil {
		t.Fatal(err)
	}
	if got := a.logRows(room); got != rows {
		t.Fatalf("the log went from %d rows to %d", rows, got)
	}
	held := false
	for _, r := range a.records(room) {
		held = held || r.Author() == n.id
	}
	if !held {
		t.Fatal("the offered record was not stored")
	}
}

// A batch of one keyless entry and one valid membership entry: the valid
// one is decided and kept, the keyless one is reported unknown_key and
// not kept.
//
// Requirements: G1
func TestAKeylessEntryBesideAValidOneLeavesTheValidOneCommitted(t *testing.T) {
	clock := lclock()
	a, obs := newLNode(t, "a", clock), newLNode(t, "obs", clock)
	room := a.create("team")
	obs.pin(room, a)
	obs.pull(room, a)
	a.change(room, Change{Kind: core.EntryAdd, Target: junkNode(3), Name: "j", History: true})
	var valid []byte
	for _, v := range a.r.rooms[room].ents {
		if v.Fields().Kind == core.EntryAdd {
			valid = v.Wire()
		}
	}
	keyless, carrier := strangerEntry(t, room, clock, a.r.rooms[room].createID)
	res, err := obs.r.Receive(context.Background(), room, 0, carrier, keyless, valid)
	if err != nil {
		t.Fatal(err)
	}
	res = res[1:]
	if res[0].Disposition != members.Dropped || res[0].Reason != core.CodeUnknownKey {
		t.Fatalf("keyless: %+v", res[0])
	}
	if res[1].Disposition != members.Accepted {
		t.Fatalf("valid: %+v", res[1])
	}
	st := obs.r.rooms[room].state
	if _, ok := st[res[0].ID]; ok || st[res[1].ID].State != store.LogAccepted {
		t.Fatalf("stored: keyless %v, valid %+v", ok, st[res[1].ID])
	}
}
