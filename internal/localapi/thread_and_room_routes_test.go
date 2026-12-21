package localapi

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestThreadRouteRejectsEmptyIDWithMaxBytesAndRoomListScopesAgents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, _ := newPair(t)
	alice := call[RegisterResp](t, m.c, "register", RegisterReq{Harness: "test", Label: "alice", Cwd: "/w/alice"})
	room := call[Room](t, m.c, "room/create", RoomReq{Room: "team"})
	call[SendResp](t, m.c, "send", SendReq{Agent: alice.ID, Room: room.ID, Text: "in team"})

	err := m.c.Call(ctx, "thread", ThreadReq{Agent: alice.ID, ID: "", MaxBytes: 1300}, &Entries{})
	if r := RefusalOf(err); r.Code != node.ErrorInvalid {
		t.Fatalf("thread with empty id and max_bytes: %+v (err %v)", r, err)
	}
	err = m.c.Call(ctx, "thread", ThreadReq{Agent: alice.ID, ID: "   ", MaxBytes: 1300}, &Entries{})
	if r := RefusalOf(err); r.Code != node.ErrorInvalid {
		t.Fatalf("thread with blank id and max_bytes: %+v (err %v)", r, err)
	}

	all := call[RoomsResp](t, m.c, "room/list", RoomListReq{})
	for _, r := range all.Rooms {
		if len(r.Agents) != 0 {
			t.Fatalf("unscoped room/list should omit agents, got %+v for %s", r.Agents, r.Label)
		}
	}
	one := call[RoomsResp](t, m.c, "room/list", RoomListReq{Room: "team"})
	if len(one.Rooms) != 1 || len(one.Rooms[0].Agents) != 1 || one.Rooms[0].Agents[0].Agent != alice.ID {
		t.Fatalf("scoped room/list agents = %+v", one.Rooms)
	}
}
