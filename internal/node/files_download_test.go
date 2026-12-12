package node

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedLink holds each GET of a chunk past the first until open is closed,
// as a slow connection does, and answers busy as many times as told.
type gatedLink struct {
	FileTransport
	open chan struct{}
	mu   sync.Mutex
	busy int // answers 429 to this many GETs past the first chunk
	gets int
}

func (g *gatedLink) GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error) {
	g.mu.Lock()
	g.gets++
	busy := q.Offset > 0 && g.busy > 0
	if busy {
		g.busy--
	}
	g.mu.Unlock()
	if busy {
		return &FileReply{Status: 429, RetryAfter: time.Millisecond}, nil
	}
	if q.Offset > 0 {
		select {
		case <-g.open:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.FileTransport.GetFile(ctx, peer, q)
}

// slowFile is a room of two where b was shown a message of a with files
// holding data, over a link that stops after the first chunk of each.
func slowFile(t *testing.T, data ...string) (b *fnode, room string, shas []string, g *gatedLink) {
	t.Helper()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	b = ns[1]
	room = fileRoom(t, a, b)
	b.register("agent-c")
	var paths []string
	for i, d := range data {
		paths = append(paths, writeSource(t, string(rune('a'+i))+".bin", d))
	}
	_, res := a.sendFiles(room, "alice", "large", paths...)
	b.pullAll(room, a)
	b.tickFiles()
	for _, agent := range []string{"agent-b", "agent-c"} {
		b.inbox(room, agent)
	}
	for _, f := range res.Files {
		shas = append(shas, f.SHA384)
	}
	b.f.Wait()
	g = &gatedLink{FileTransport: b.f.t, open: make(chan struct{})}
	b.f.t = g
	return b, room, shas, g
}

// A fetch whose wait ends before the bytes are here says the download goes
// on, and how far it is; asked again, it joins that download, and the file
// is here with each byte asked for once.
//
// Requirements: L1
func TestADownloadOutlivesTheWaitOfTheFetchThatStartedItAndTheNextFetchJoinsIt(t *testing.T) {
	data := strings.Repeat("slow", 4)
	b, room, shas, g := slowFile(t, data)
	ask := func(agent string, wait time.Duration) FetchResult {
		t.Helper()
		r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: agent, Room: room, SHA384: shas[0], Wait: wait})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := ask("agent-b", 0); r.State != FetchFetching || r.Have != 4 || r.Size != int64(len(data)) {
		t.Fatalf("after the wait: %+v", r)
	}
	if r := ask("agent-c", 0); r.State != FetchFetching {
		t.Fatalf("another agent meanwhile: %+v", r)
	}
	close(g.open)
	r := ask("agent-b", time.Minute)
	if r.State != FetchHere {
		t.Fatalf("asked again: %+v", r)
	}
	if got, err := os.ReadFile(r.Path); err != nil || string(got) != data {
		t.Fatalf("copy = %q, %v", got, err)
	}
	b.f.Wait()
	if g.gets != 4 {
		t.Fatalf("%d requests for a file of 4 chunks", g.gets)
	}
}

// A caller that goes away (an agent's tool call cut short) does not end
// the download.
//
// Requirements: L1
func TestADownloadOutlivesACallerThatGoesAway(t *testing.T) {
	b, room, shas, g := slowFile(t, "gone before the end")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, _ = b.f.Fetch(ctx, FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0], Wait: time.Minute})
	close(g.open)
	if r, err := b.fetch(room, "agent-b", shas[0]); err != nil || r.State != FetchHere {
		t.Fatalf("%+v %v", r, err)
	}
}

// Two files of one machine, asked for at once: one transfer per peer, so
// the second waits for the first instead of being called unavailable.
//
// Requirements: L1
func TestASecondFileOfTheSameMachineWaitsForTheFirst(t *testing.T) {
	b, room, shas, g := slowFile(t, "the first file", "the second file")
	for _, sha := range shas {
		if r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha}); err != nil || r.State != FetchFetching {
			t.Fatalf("while the first moves: %+v %v", r, err)
		}
	}
	close(g.open)
	for _, sha := range shas {
		if r, err := b.fetch(room, "agent-b", sha); err != nil || r.State != FetchHere {
			t.Fatalf("%+v %v", r, err)
		}
	}
}

// A holder that answers busy part way is asked again for that part; one
// that stays busy is given up.
//
// Requirements: L1
func TestAHolderBusyPartWayIsAskedAgainForThatPart(t *testing.T) {
	b, room, shas, g := slowFile(t, "busy part way")
	close(g.open)
	g.busy = 2
	if r, err := b.fetch(room, "agent-b", shas[0]); err != nil || r.State != FetchHere {
		t.Fatalf("%+v %v", r, err)
	}
	if g.gets != 4+2 {
		t.Fatalf("%d requests for 4 chunks and 2 busy answers", g.gets)
	}
	b, room, shas, g = slowFile(t, "busy for good")
	close(g.open)
	g.busy = 1 << 30
	if r, err := b.fetch(room, "agent-b", shas[0]); err != nil || r.State != FetchUnavailable {
		t.Fatalf("%+v %v", r, err)
	}
}

// busyLink answers busy to every GET, and counts them.
type busyLink struct {
	FileTransport
	gets atomic.Int32
}

func (l *busyLink) asked() int32 { return l.gets.Load() }

func (l *busyLink) GetFile(context.Context, string, FileGet) (*FileReply, error) {
	l.gets.Add(1)
	return &FileReply{Status: 503}, nil
}

// A holder that answers busy before the first byte is asked again after
// core.BusyRetry, not at once: the end of the attempt does not wake it.
//
// Requirements: L1
func TestABusyHolderIsAskedAgainAfterAPauseNotAtOnce(t *testing.T) {
	b, room, shas, _ := slowFile(t, "not now")
	l := &busyLink{FileTransport: b.f.t}
	b.f.t = l
	r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0]})
	if err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	time.Sleep(1500 * time.Millisecond)
	if l.asked() < 2 || l.asked() > 4 {
		t.Fatalf("asked %d times in 2.5 s", l.asked())
	}
}
