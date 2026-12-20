package node

import (
	"context"
	"testing"
)

func TestTheSenderOfAWithdrawnMessageIsAnsweredGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "withdraw me"))
	sha := res.Files[0].SHA384

	if r, err := a.fetch(room, "alice", sha); err != nil || r.State != FetchHere {
		t.Fatalf("before the withdraw: %+v %v", r, err)
	}
	a.tick()
	if _, err := a.m.Withdraw(ctx, room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	a.tick()

	g, err := a.f.Fetch(ctx, FetchOpts{Agent: "alice", Room: room, SHA384: sha, Message: msg})
	if err != nil || g.State != FetchGone || g.Reason != "withdrawn" {
		t.Fatalf("after the withdraw: %+v %v", g, err)
	}
}
