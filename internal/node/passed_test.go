package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Two sessions share bob's label. While one lists the inbox, a change arrives
// and the other confirms other mail, which moves the cursor.
func TestAWithdrawalWhileAnotherSessionConfirmsIsNeverPassedUnsaid(t *testing.T) {
	t.Parallel()
	for name, more := range map[string]bool{"more mail, also in another room": true, "nothing else": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSurf(t)
			alice, bob := e.agent("alice"), e.agent("bob")
			team, err := e.s.CreateRoom(t.Context(), "team")
			if err != nil {
				t.Fatal(err)
			}
			confirm := func(id string) SeenResult {
				t.Helper()
				res, err := e.s.Seen(t.Context(), bob, []store.Read{{Key: id, Version: id}})
				if err != nil {
					t.Fatal(err)
				}
				return res[0]
			}
			other := e.send(SendInput{Agent: alice, Text: "other", To: []string{bob}})
			e.look(bob, InboxOpts{})
			var elsewhere Sent
			if more {
				elsewhere = e.send(SendInput{Agent: alice, Room: team.ID, Text: "elsewhere", To: []string{bob}})
			}
			gone := e.send(SendInput{Agent: alice, Text: "gone", To: []string{bob}})
			want, looks := []string{}, 0
			if more {
				e.send(SendInput{Agent: alice, Text: "kept", To: []string{bob}})
				want = []string{"message:elsewhere", "message:kept"}
			}
			e.s.scanned = func(int, time.Time) {
				if looks++; looks > 1 {
					return
				}
				e.send(SendInput{Agent: alice, Replaces: gone.ID})
				if more {
					e.send(SendInput{Agent: alice, Replaces: elsewhere.ID})
				}
				if res := confirm(other.ID); !res.Confirmed {
					t.Errorf("%+v", res)
				}
			}
			wantKinds(t, e.look(bob, InboxOpts{}).Entries, want...)
			if more != (looks == 1) {
				t.Errorf("%d looks", looks)
			}
			if res := confirm(gone.ID); res.Reason != SeenNotShown {
				t.Fatalf("a message the read left out: %+v", res)
			}
			if more { // shown, so its withdrawal is told
				wantKinds(t, e.look(bob, InboxOpts{}).Entries, "message:kept", "withdrawn:")
			}
		})
	}
}

func TestAWithdrawalWhileAMessageIsBeingListedIsToldAtTheNextRead(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	gone := e.send(SendInput{Agent: alice, Text: "gone", To: []string{bob}})
	e.s.scanned = func(int, time.Time) {
		e.s.scanned = nil
		e.send(SendInput{Agent: alice, Replaces: gone.ID})
	}
	wantKinds(t, e.look(bob, InboxOpts{}).Entries, "message:gone")
	wantKinds(t, e.look(bob, InboxOpts{}).Entries, "withdrawn:")
}

func TestAnEditOfAShownPostBehindTheCursorIsToldAlsoAfterTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	put := r.remote("writer")
	post := put(core.RecordFields{Text: "v0"})
	put(core.RecordFields{Text: "never shown to carol", To: r.to("bob")})
	page := r.inbox("bob")
	r.seen("bob", page[1:])
	r.now = r.now.Add(RoomWideFor)
	put(core.RecordFields{Text: "brief", To: r.to("bob", "carol")})
	wantKinds(t, r.read("bob"), "message:brief")
	wantKinds(t, r.read("carol"), "message:brief")
	r.now = r.now.Add(-time.Hour)
	put(core.RecordFields{Kind: core.KindReplace, Ref: post, Version: 1, Text: "v1"})
	put(core.RecordFields{Text: "after", To: r.to("bob")})
	es := r.inbox("bob")
	wantKinds(t, es, "replaced:v1", "message:after")
	r.seen("bob", es[1:])
	wantKinds(t, r.read("bob"), "replaced:v1")
	r.seen("bob", page[:1])
	r.restart()
	wantKinds(t, r.read("bob"))
	wantKinds(t, r.read("carol"))
}
