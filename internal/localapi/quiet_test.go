package localapi

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// [A2, D96] The sentence names up to three machines with their times and
// counts the rest, so its size does not grow with the addressees.
func TestQuietTextNamesThreeMachinesAndCountsTheRest(t *testing.T) {
	one := QuietText([]QuietMachine{{Machine: "2b802b12", LastHeard: "2026-11-28T19:51:23.719Z"}})
	if !strings.Contains(one, "over 60 minutes") || !strings.HasSuffix(one, "saved and waits") || !strings.Contains(one, "with: 2b802b12 (last 2026-11-28T19:51Z).") {
		t.Fatalf("one: %q", one)
	}
	if never := QuietText([]QuietMachine{{Machine: "2b802b12"}}); !strings.Contains(never, "2b802b12 (never)") {
		t.Fatalf("never: %q", never)
	}
	full := strings.Repeat("a", 64)
	many := make([]QuietMachine, 32)
	for i := range many {
		many[i] = QuietMachine{Machine: full, LastHeard: "2026-11-28T19:51:23.719Z"}
	}
	got := QuietText(many)
	if strings.Count(got, full) != 3 || !strings.Contains(got, " and 29 more.") || len(got) > 500 {
		t.Fatalf("many, %d bytes: %q", len(got), got)
	}
}

// Two machines with one short id: a send to an agent of the other, and a
// reply to it that names nobody, say that the other has gone quiet, by its
// full id, with when it was last heard from.
func TestASendNamesAQuietMachineByItsFullIDWhenShortIDsCollide(t *testing.T) {
	sa, sb := sha256.Sum256([]byte("rooms test twin-111341")), sha256.Sum256([]byte("rooms test twin-23537"))
	a, b := newPairSeeds(t, sa[:], sb[:])
	room := call[Room](t, a.c, "room/create", RoomReq{Room: "team"})
	inv := call[InviteResp](t, a.c, "room/invite", InviteReq{Room: room.ID, Role: node.RoleMember})
	pv := call[PreviewResp](t, b.c, "room/join", JoinReq{Token: inv.Token})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	q := call[RequestsResp](t, a.c, "requests", Empty{}).Requests[0]
	call[ConfirmResp](t, a.c, "confirm", ConfirmReq{ID: q.ID, Text: q.Text, Approve: true})
	call[AcceptResp](t, b.c, "room/join/accept", AcceptReq{Token: inv.Token, Preview: pv.Preview})
	alice := call[store.Agent](t, a.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"}).ID
	bob := call[store.Agent](t, b.c, "register", RegisterReq{Harness: "test", Label: "bob", Cwd: "/w/bob"}).ID
	asked := call[SendResp](t, b.c, "send", SendReq{Agent: bob, Room: room.ID, Text: "ready?"})
	pullFrom(t, a, b, room.ID)

	if r := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "yes", ReplyTo: asked.ID}); len(r.Quiet) != 0 {
		t.Fatalf("heard from just now: %+v", r.Quiet)
	}
	a.ahead(node.QuietAfter + time.Minute)
	for name, req := range map[string]SendReq{
		"addressed": {Agent: alice, Room: room.ID, Text: "still there?", To: []string{"bob@" + b.id}},
		"reply":     {Agent: alice, Text: "still there?", ReplyTo: asked.ID},
	} {
		r := call[SendResp](t, a.c, "send", req)
		if len(r.Quiet) != 1 || r.Quiet[0].Machine != b.id {
			t.Fatalf("%s: quiet %+v, want %s", name, r.Quiet, b.id)
		}
		if _, err := time.Parse(time.RFC3339, r.Quiet[0].LastHeard); err != nil {
			t.Errorf("%s: last heard %q", name, r.Quiet[0].LastHeard)
		}
	}
}

func TestQuietMachinesSkipsMissingRecipientIDs(t *testing.T) {
	to := []core.Addressee{{Node: "one"}, {Node: "two"}}
	quiet := []node.QuietMachine{{Node: "two"}, {Node: "other"}, {Node: "one"}}
	got := quietMachinesOf(to, []string{"worker@1234abcd"}, quiet)
	if len(got) != 1 || got[0].Machine != "1234abcd" {
		t.Fatalf("quiet machines: %+v", got)
	}
}
