package node

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"
)

// A download cut for being slow is counted as `slow` (PROTOCOL 10.3:
// "Each response must finish within 120 seconds and keep at least 64 KiB
// a second over any 30 seconds; otherwise it is cut and counted as
// `slow`"), and that is the answer the fetch and the trace then show of
// the holder.

// dribbleBody gives head at once and then holds the rest until closed,
// as a holder that trickles bytes does.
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
	case <-time.After(30 * time.Second): // a cut that never comes fails the test, not hangs it
		return 0, io.ErrUnexpectedEOF
	}
}

func (b *dribbleBody) Close() error {
	b.once.Do(func() { close(b.done) })
	return nil
}

// slowLink answers the first GET of a file with a body that trickles: a
// few bytes, then nothing until cut.
type slowLink struct {
	FileTransport
	swapped bool
}

func (l *slowLink) GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error) {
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

// Requirements: L1, T3
func TestADownloadCutForBeingSlowIsCountedSlow(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	_, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "ten bytes!"))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles() // the manifest is fetched; the bytes are not
	b.inbox(room, "agent-b")
	b.f.Wait()

	// The cut below the minimum rate, in a window short enough for a test.
	oldWindow, oldRate := fileRateWindow, fileMinRate
	fileRateWindow, fileMinRate = 200*time.Millisecond, 1<<20
	t.Cleanup(func() { fileRateWindow, fileMinRate = oldWindow, oldRate })
	b.f.t = &slowLink{FileTransport: b.f.t}

	r, err := b.fetch(room, "agent-b", sha)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != FetchUnavailable {
		t.Fatalf("state = %q, want %q: %+v", r.State, FetchUnavailable, r)
	}
	// The holder was asked, trickled bytes and was cut: its last answer
	// is slow, not failed.
	if len(r.Holders) != 1 || r.Holders[0].Node != a.id {
		t.Fatalf("holders = %+v, want one of the author", r.Holders)
	}
	if got := r.Holders[0].Answer; got != "slow" {
		t.Fatalf("a cut slow response is counted %q; PROTOCOL 10.3 says it is cut and counted as `slow`", got)
	}
}
