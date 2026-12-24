package localapi

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestAPersonsReplyClearsTheQuestionWithAndWithoutAFile(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	human := call[store.Agent](t, m.c, "register", RegisterReq{Harness: node.HumanLabel, Label: node.HumanLabel}).ID
	open := func() int {
		qs, err := m.s.Questions(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(qs)
	}
	reply := func(name string, ask bool, files []string) {
		call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Ask: &ask})
		q := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: name + "?", To: []string{node.HumanLabel}})
		if open() != 1 {
			t.Fatalf("%s: the question is not open", name)
		}
		r := call[SendResp](t, m.c, "send", SendReq{Agent: human, ReplyTo: q.ID, Text: "y", Files: files})
		if ask {
			if n := open(); n != 1 {
				t.Fatalf("%s: a reply that still waits closed the question (%d open)", name, n)
			}
			m.approve(t, r.Request)
		}
		if n := open(); n != 0 {
			t.Fatalf("%s: %d questions still open", name, n)
		}
	}
	reply("text", false, nil)
	reply("file sent at once", false, []string{writeFile(t, "a.log", "a log")})
	reply("file confirmed later", true, []string{writeFile(t, "b.log", "b log")})
}

func TestASendNamesAnAbsentAddresseeByItsFullIDWhenShortIDsCollide(t *testing.T) {
	t.Parallel()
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

	if r := call[SendResp](t, a.c, "send", SendReq{Agent: alice, Text: "yes", ReplyTo: asked.ID}); len(r.Notes) != 0 {
		t.Fatalf("heard from just now: %q", r.Notes)
	}
	a.ahead(node.QuietAfter + time.Minute)
	for name, req := range map[string]SendReq{
		"addressed": {Agent: alice, Room: room.ID, Text: "still there?", To: []string{"bob@" + b.id}},
		"reply":     {Agent: alice, Text: "still there?", ReplyTo: asked.ID},
	} {
		r := call[SendResp](t, a.c, "send", req)
		if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "bob@"+b.id+" (no contact with its machine for 1h 1m)") {
			t.Fatalf("%s: %q", name, r.Notes)
		}
	}
}

func TestAReplacementWithFilesNamesItsOwnRecordAndTheMessage(t *testing.T) {
	t.Parallel()
	m := newFilesMachine(t)
	ask := false
	call[RoomFiles](t, m.c, "room/files", RoomFilesReq{Room: "team", Ask: &ask})
	first := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Room: "team", Text: "a", Files: []string{writeFile(t, "a.log", "a log")}})
	if first.ID == "" || first.ID != first.Message {
		t.Fatalf("%+v", first)
	}
	r := call[SendResp](t, m.c, "send", SendReq{Agent: m.alice, Replaces: first.ID, Text: "b", Files: []string{writeFile(t, "b.log", "b log")}})
	if r.State != node.RequestSent || r.Message != first.ID || r.ID == "" || r.ID == first.ID {
		t.Fatalf("%+v", r)
	}
	es := call[Entries](t, m.c, "thread", ThreadReq{Agent: m.alice, ID: first.ID}).Entries
	if len(es) != 1 || es[0].Version != r.ID {
		t.Fatalf("the replacement is %+v, answered %s", es, r.ID)
	}
}
