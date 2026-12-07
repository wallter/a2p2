package node

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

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
// authors it admits, so the response is applied directly, as one from a
// server whose page answers detail asked for n would be.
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
	p := prepared{req: &PullRequest{V: PullVersion, Room: room, Snap: strings.Repeat("0", core.HashHexLen)},
		at: *c.clock, order: c.x.next()}
	resp := &PullResponse{V: PullVersion, Log: PullLog{Heads: []string{gid}, Entries: []json.RawMessage{grant}},
		Page: []json.RawMessage{firstRecordWire(t, n, room)}}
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
