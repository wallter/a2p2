package node

import (
	"context"
	"testing"
)

// TestHuntTheSenderOfAWithdrawnMessageIsAnsweredGone: the agent that sent
// a message with files fetches its file while the message is live — the
// shown rule exempts the sending agent on the author's machine (PROTOCOL
// 10.6, as TestOnTheAuthorsMachineOnlyTheSendingAgentMayFetchWithoutBeingShown
// checks). When the author withdraws the message, a fetch naming it must be
// answered gone, reason withdrawn — the state PROTOCOL 10.6 lists for a
// withdrawn message — and shownAny's own branch says the agent that sent it
// on this machine needs no mark for that (files_fetch.go:833). But
// messageFiles returns early for a withdrawn record without setting Author
// (files_sweep.go:70-72), so selfAuth is false and the exemption never
// fires: the sender of the withdrawn message is answered not_shown and told
// to read a message that lists nothing, as the refusal itself says.
func TestTheSenderOfAWithdrawnMessageIsAnsweredGone(t *testing.T) {
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "withdraw me"))
	sha := res.Files[0].SHA384
	// While the message is live the sender fetches her own file without
	// being shown it: she wrote the winning version on this machine.
	if r, err := a.fetch(room, "alice", sha); err != nil || r.State != FetchHere {
		t.Fatalf("before the withdraw: %+v %v", r, err)
	}
	a.tick()
	if _, err := a.m.Withdraw(ctx, room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	a.tick()
	// The message is withdrawn and its list forgotten with it. The fetch
	// that names the message is answered gone, reason withdrawn, for the
	// agent that sent it on the author's machine: not_shown is the answer
	// for every other id without a mark, and the sender wrote the version
	// that listed the file.
	g, err := a.f.Fetch(ctx, FetchOpts{Agent: "alice", Room: room, SHA384: sha, Message: msg})
	if err != nil || g.State != FetchGone || g.Reason != "withdrawn" {
		t.Fatalf("after the withdraw: %+v %v", g, err)
	}
}
