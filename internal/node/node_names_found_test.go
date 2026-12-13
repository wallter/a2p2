package node_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// toFar carries a join request straight to Far's join server, as
// surfacetest's joinNet does.
type toFar struct {
	admin string
	key   *core.PublicKey
	js    *node.JoinServer
}

func (r toFar) Join(ctx context.Context, _ []string, check func(string) error, body []byte) (node.JoinReply, error) {
	if err := check(r.admin); err != nil {
		return node.JoinReply{}, err
	}
	return r.js.Handle(ctx, r.key, "127.0.0.1", body), nil
}

// Two machines of a room can carry the same name as the room list and
// status show it: the room's log records the name of the machine a grant
// admitted, while the room's creator carries a name only the join's preview
// gives (its create entry names nobody). A name several machines carry is
// refused, naming them (D109; the machineNamed comment): the send must not
// silently reach one of them. A third machine joining here carries the
// name Far has, and the room list then shows two machines named m7.
func TestAMachineNameSeveralMachinesCarryIsRefused(t *testing.T) {
	p := surfacetest.NewPair(t)
	ctx := t.Context()

	// A third machine named m7 (Far's name) joins the room.
	st3, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st3.Close() })
	kb := make([]byte, core.PrivateKeySize)
	kb[0], kb[32], kb[len(kb)-1] = 9, 9, 1
	key3, err := core.NewPrivateKey(kb)
	if err != nil {
		t.Fatal(err)
	}
	m3 := node.NewMachine(st3, key3, node.MachineOpts{})
	rooms3, err := node.OpenRooms(ctx, m3)
	if err != nil {
		t.Fatal(err)
	}
	fjs := node.NewJoinServer(p.Far.Rooms)
	fjs.SetName("m7")
	j3 := node.NewJoiner(rooms3, toFar{admin: p.Far.ID, key: key3.Public(), js: fjs}, node.JoinerOpts{Name: "m7"})
	s3, err := node.OpenSurface(ctx, m3, rooms3, node.SurfaceOpts{Name: "m7", Joiner: j3, Book: node.NewAddrBook(),
		Addrs:   func() []string { return []string{"127.0.0.1:7444"} },
		Network: node.Network{State: node.NetworkOn, Listen: "127.0.0.1:7444"}})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := p.Far.S.Invite(ctx, p.Room, node.RoleMember, true)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := s3.JoinPreview(ctx, inv.Token, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s3.JoinAccept(ctx, inv.Token, pv.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	qs, err := p.Far.S.Waiting(ctx)
	if err != nil || len(qs) != 1 {
		t.Fatalf("requests %+v %v", qs, err)
	}
	if _, err := p.Far.S.Confirm(ctx, qs[0].ID, true, false, "", qs[0].Text); err != nil {
		t.Fatal(err)
	}
	if _, err := s3.JoinAccept(ctx, inv.Token, pv.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	p.Deliver(t)

	// The room list shows two machines named m7: Far by the join's preview,
	// the third by the room's log. The premise of the test.
	rooms, err := p.Here.S.RoomList(ctx, p.Room)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	for _, r := range rooms {
		for _, m := range r.Members {
			if m.Name == "m7" {
				shown++
			}
		}
	}
	if shown != 2 {
		t.Fatalf("the room list shows %d machines named m7, want 2", shown)
	}

	// "lead@m7" is the name the room list shows for two machines: it must
	// be refused, naming them; it must not silently reach one of them.
	sender, err := p.Here.S.Register(ctx, "test", "me2", "/w/me2")
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.Here.S.Send(ctx, node.SendInput{Agent: sender.ID, Room: p.Room, Text: "hi", To: []string{"lead@m7"}})
	if err == nil {
		t.Fatalf("to lead@m7, a name two machines of the room carry as the room list shows it, was not refused: the send addressed %+v", s.To)
	}
	t.Logf("refused: %v", err)
}
