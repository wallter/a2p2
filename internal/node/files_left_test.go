package node

import (
	"context"
	"sync"
	"testing"
)

func TestARoomLeftDuringAFetchEndsTheFetchWithAnAnswer(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	_, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "left while fetching"))
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	var once sync.Once
	b.m.testHook = func(p string) error {
		if p == "files:downloaded" {
			once.Do(func() {
				if err := b.r.Leave(context.Background(), room); err != nil {
					t.Errorf("leave: %v", err)
				}
			})
		}
		return nil
	}
	t.Cleanup(func() { b.m.testHook = nil })
	r, err := b.fetch(room, "agent-b", res.Files[0].SHA384)
	if err == nil && r.State == "" {
		t.Fatalf("the fetch ended without a state or an error: %+v", r)
	}
	if r.State == FetchHere {
		t.Fatalf("a copy was made for a room that was left: %+v", r)
	}
}
