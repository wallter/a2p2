package node

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestAPromotionAndALeaveAtTheSameTimeBothFinish(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var at func()
	onGate := func(p string) error {
		mu.Lock()
		f := at
		if p == "files:gate" {
			at = nil
		}
		mu.Unlock()
		if p == "files:gate" && f != nil {
			f()
		}
		return nil
	}

	for i := range 8 {
		ns := filesNet(t, "a", "b")
		a, b := ns[0], ns[1]
		b.m.testHook = onGate
		a.net.noInbound[a.id] = true
		room := fileRoom(t, a, b)
		other := b.create("other")
		msg, res := a.sendFiles(room, "alice", "from behind a wall", writeSource(t, "w.txt", "uploaded bytes"))
		a.pullAll(room, b)
		b.tickFiles()
		a.pullAll(room, b)
		if !listHere(t, b, room, msg) {
			t.Fatal("the list did not come by upload")
		}
		b.inbox(room, "agent-b")
		if r, err := b.fetch(room, "agent-b", res.Files[0].SHA384); err != nil || r.State != FetchComing {
			t.Fatalf("first fetch %+v %v", r, err)
		}
		left := make(chan error, 1)
		mu.Lock()
		at = func() {
			go func() { left <- b.r.Leave(context.Background(), other) }()
			time.Sleep(time.Duration(5+i*5) * time.Millisecond)
		}
		mu.Unlock()
		done := make(chan struct{})
		go func() { a.pullAll(room, b); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatalf("run %d: the promotion did not finish (a lock cycle with the leave)", i)
		}
		select {
		case err := <-left:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("run %d: the leave did not finish", i)
		}
		if how := heldFor(t, b, room, res.Files[0].SHA384, msg); how == "" {
			t.Fatalf("run %d: the upload was not promoted", i)
		}
		b.send(room, "agent-b", "pulls go on")
		a.pullAll(room, b)
	}
}
