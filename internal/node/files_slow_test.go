package node

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

type dribbleBody struct {
	head []byte
	off  int
	done chan struct{}
	once sync.Once
}

func (b *dribbleBody) Read(p []byte) (int, error) {
	if b.off < len(b.head) {
		n := copy(p, b.head[b.off:])
		b.off += n
		return n, nil
	}
	select {
	case <-b.done:
		return 0, io.ErrClosedPipe
	case <-time.After(30 * time.Second):
		return 0, io.ErrUnexpectedEOF
	}
}

func (b *dribbleBody) Close() error {
	b.once.Do(func() { close(b.done) })
	return nil
}

type slowLink struct {
	wire.FileTransport
	swapped bool
}

func (l *slowLink) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	rep, err := l.FileTransport.GetFile(ctx, peer, q)
	if err != nil || l.swapped || q.Offset != 0 || rep.Body == nil {
		return rep, err
	}
	l.swapped = true
	head := make([]byte, 2)
	_, _ = io.ReadFull(rep.Body, head)
	_ = rep.Body.Close()
	rep.Body = &dribbleBody{head: head, done: make(chan struct{})}
	return rep, nil
}

func TestADownloadCutForBeingSlowIsCountedSlow(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	_, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "ten bytes!"))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	b.f.Wait()

	b.f.limits = func() wire.RateLimits {
		l := wire.TransferLimits()
		l.Window, l.MinRate = 200*time.Millisecond, 1<<20
		return l
	}
	b.f.t = &slowLink{FileTransport: b.f.t}

	r, err := b.fetch(room, "agent-b", sha)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != FetchUnavailable {
		t.Fatalf("state = %q, want %q: %+v", r.State, FetchUnavailable, r)
	}

	if len(r.Holders) != 1 || r.Holders[0].Node != a.id {
		t.Fatalf("holders = %+v, want one of the author", r.Holders)
	}
	if got := r.Holders[0].Answer; got != "slow" {
		t.Fatalf("a cut slow response is counted %q; PROTOCOL 10.3 says it is cut and counted as `slow`", got)
	}
}
