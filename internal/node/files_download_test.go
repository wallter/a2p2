package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// gatedLink holds each GET of a chunk past the first until open is closed,
// as a slow connection does, and answers busy as many times as told.
type gatedLink struct {
	FileTransport
	open chan struct{}
	mu   sync.Mutex
	busy int // answers 429 to this many GETs past the first chunk
	gets int
	zero int // GETs from offset 0
}

// held waits until a GET past the first chunk is held.
func (g *gatedLink) held(t *testing.T) {
	t.Helper()
	for range 500 {
		g.mu.Lock()
		n := g.gets
		g.mu.Unlock()
		if n >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no second chunk was asked for")
}

func (g *gatedLink) GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error) {
	g.mu.Lock()
	g.gets++
	if q.Offset == 0 {
		g.zero++
	}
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
	b.f.busyRetry = time.Millisecond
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
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		_, _ = b.f.Fetch(ctx, FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0], Wait: time.Minute})
	}()
	g.held(t)
	cancel()
	<-gone
	close(g.open)
	b.f.Wait() // the download ends with nobody asking
	if r, err := b.fetch(room, "agent-b", shas[0]); err != nil || r.State != FetchHere || g.zero != 1 {
		t.Fatalf("%+v %v; %d requests from the start", r, err, g.zero)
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
	b.f.busyRetry = time.Second
	r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0]})
	if err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	time.Sleep(1500 * time.Millisecond)
	if l.asked() < 2 || l.asked() > 4 {
		t.Fatalf("asked %d times in about 2.5 s", l.asked())
	}
}

// Two downloads waiting for one busy holder do not wake each other: each
// keeps its own pause, though an attempt of one frees a slot.
//
// Requirements: L1
func TestTwoDownloadsFromABusyHolderDoNotWakeEachOther(t *testing.T) {
	b, room, shas, _ := slowFile(t, "one", "two")
	l := &busyLink{FileTransport: b.f.t}
	b.f.t = l
	b.f.busyRetry = time.Hour
	for _, sha := range shas {
		if r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha}); err != nil || r.State != FetchFetching {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if l.asked() != 2 {
		t.Fatalf("asked %d times, not once for each file", l.asked())
	}
	b.f.Close()
}

// When the daemon's run ends (networking turned off, or changed), its
// downloads end with it: nothing more is asked, no part is left, and none
// starts after.
//
// Requirements: L1, N4
func TestNoDownloadOutlivesTheDaemonsRun(t *testing.T) {
	b, room, shas, g := slowFile(t, "cut by net off", "never started")
	go func() {
		_, _ = b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0], Wait: time.Minute})
	}()
	g.held(t)
	b.f.Close() // returns only when the download ended
	asked := g.gets
	close(g.open)
	if _, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[1]}); err == nil {
		t.Fatal("a download started after Close")
	}
	if g.gets != asked {
		t.Fatalf("%d requests after Close", g.gets-asked)
	}
	if b.fileStateOf(t, room, shas[0]) != FileStateNotFetched {
		t.Fatal("a part was left")
	}
}

// A file withdrawn while its download waits for its turn ends the wait.
//
// Requirements: L1, T5
func TestAWithdrawEndsADownloadWaitingForItsTurn(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "soon withdrawn", writeSource(t, "x.txt", "not for long"))
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	b.f.busyRetry = time.Millisecond
	release, err := b.f.tr.take(a.id, dirIn) // another file is moving
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	sha := res.Files[0].SHA384
	a.tick() // the machines share the clock, which the download reads
	if r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha}); err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	b.mustPull(room, a.pnode, PullOpts{Offer: true})
	b.f.Wait() // returns only when the download gave up its turn
}

// Downloads that wait are bounded: past core.MaxDownloads a new one is
// refused, and one in progress is still joined.
//
// Requirements: L1
func TestDownloadsWaitingAreBounded(t *testing.T) {
	b, room, shas, g := slowFile(t, "the one in progress", "one too many")
	ask := func(sha string) (FetchResult, error) {
		return b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha})
	}
	if r, err := ask(shas[0]); err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	b.f.mu.Lock()
	for i := range core.MaxDownloads - 1 {
		b.f.pulls[[3]string{"other", fmt.Sprint(i), ""}] = &pulling{done: make(chan struct{})}
	}
	b.f.mu.Unlock()
	var ue *UserError
	if _, err := ask(shas[1]); !errors.As(err, &ue) || ue.Code != ErrorRateLimited {
		t.Fatalf("past the bound: %v", err)
	}
	if r, err := ask(shas[0]); err != nil || r.State != FetchFetching {
		t.Fatalf("joining: %+v %v", r, err)
	}
	close(g.open)
	b.f.Wait()
}

// Many file lists that wait for one busy machine schedule one retry.
//
// Requirements: L1
func TestListsWaitingForABusyMachineScheduleOneRetry(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	for _, n := range []string{"1", "2", "3"} {
		a.sendFiles(room, "alice", "list "+n, writeSource(t, n, n))
	}
	b.pullAll(room, a)
	release, err := b.f.tr.take(a.id, dirIn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	b.tickFiles()
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	if len(b.f.soonDue) != 1 || len(b.f.tried) != 0 {
		t.Fatalf("%d retries due, %d lists counted as asked", len(b.f.soonDue), len(b.f.tried))
	}
}

// fileStateOf is what an entry says of file sha.
func (n *fnode) fileStateOf(t *testing.T, room, sha string) string {
	t.Helper()
	var msgs []string
	var out string
	if err := n.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		if msgs, err = rd.MessagesListing(room, sha); err == nil && len(msgs) == 1 {
			out = itemState(rd, room, msgs[0], sha)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
