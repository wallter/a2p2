package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAnAgentThatOnlyConfirmsMailToItWalksNoMoreAsExpiredPostsPileUp(t *testing.T) {
	t.Parallel()
	e, alice, bob, pass := clockSurf(t)
	visited := func() int {
		t.Helper()
		for range 2 * walkBatch {
			e.send(SendInput{Agent: alice, Text: "to the room"})
		}
		pass(RoomWideFor)
		confirm := func() {
			t.Helper()
			brief := e.send(SendInput{Agent: alice, Text: "brief", To: []string{bob}})
			e.look(bob, InboxOpts{Rooms: []string{e.s.LocalRoom()}})
			res, err := e.s.Seen(t.Context(), bob, []store.Read{{Key: brief.ID, Version: brief.ID}})
			if err != nil || !res[0].Confirmed {
				t.Fatalf("%+v %v", res, err)
			}
		}
		confirm()
		n := 0
		e.s.m.keepHook = func() { n++ }
		defer func() { e.s.m.keepHook = nil }()
		e.look(bob, InboxOpts{})
		return n
	}
	first := visited()
	for range 3 {
		visited()
	}
	if last := visited(); last > first || last > walkBatch {
		t.Fatalf("a look visits %d records, at first %d", last, first)
	}
}

func TestAWithdrawalOrEditOfAShownMessageIsToldOnceInWhateverOrderTheReaderConfirms(t *testing.T) {
	t.Parallel()
	for _, late := range []bool{false, true} {
		r := newRig(t)
		put := r.remote("writer")
		gone := put(core.RecordFields{Text: "gone", To: r.to("bob")})
		edited := put(core.RecordFields{Text: "v0"})
		page := r.inbox("bob")
		wantKinds(t, page, "message:gone", "message:v0")
		r.now = r.now.Add(RoomWideFor)
		put(core.RecordFields{Kind: core.KindWithdraw, Ref: gone})
		put(core.RecordFields{Kind: core.KindReplace, Ref: edited, Version: 1, Text: "v1"})
		put(core.RecordFields{Text: "after", To: r.to("bob")})
		notices := r.inbox("bob")
		wantKinds(t, notices, "withdrawn:", "replaced:v1", "message:after")
		wantKinds(t, r.inbox("carol"))
		r.seen("bob", notices[2:])
		if !late {
			r.seen("bob", page)
		}
		wantKinds(t, r.read("bob"), "withdrawn:", "replaced:v1")
		if late {
			r.seen("bob", page)
		}
		wantKinds(t, r.read("bob"))
		r.restart()
		wantKinds(t, r.read("bob"))
	}
}
