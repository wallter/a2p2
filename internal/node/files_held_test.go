package node

import (
	"os"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestASecondMessageWithBytesAlreadyHeldIsAnsweredWithoutATransfer(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	const data = "the same numbers twice"
	sha := core.SHA384Hex([]byte(data))
	first, _ := a.sendFiles(room, "alice", "the numbers", writeSource(t, "n.txt", data))
	second, _ := a.sendFiles(room, "alice", "the same ones again", writeSource(t, "n.txt", data))
	b.pullAll(room, a)
	b.inbox(room, "agent-b")
	b.tickFiles() // the lists of files come after the messages
	b.inbox(room, "agent-b")

	get := func(msg string) string {
		t.Helper()
		res, err := b.f.Fetch(t.Context(), FetchOpts{Agent: "agent-b", Room: room, Message: msg, SHA384: sha, Wait: time.Duration(core.MaxFetchWaitMS) * time.Millisecond})
		b.f.Wait()
		if err != nil || res.State != FetchHere {
			t.Fatalf("fetch for %s: %+v %v", msg, res, err)
		}
		got, err := os.ReadFile(res.Path)
		if err != nil || string(got) != data {
			t.Fatalf("the copy of %s: %q %v", msg, got, err)
		}
		return res.Path
	}
	get(first)
	asked := len(a.fn.asked)
	if asked == 0 {
		t.Fatal("the first fetch asked nobody, so this test shows nothing")
	}
	get(second)
	if n := len(a.fn.asked); n != asked {
		t.Fatalf("the bytes were asked for again: %d requests, then %d", asked, n)
	}
	if how := heldFor(t, b, room, sha, second); how != store.HowLocal {
		t.Fatalf("the second message holds the file %q", how)
	}
}
