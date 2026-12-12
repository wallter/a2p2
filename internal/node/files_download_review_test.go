package node

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// scriptLink answers the GETs to some peers itself.
type scriptLink struct {
	FileTransport
	answer func(ctx context.Context, peer string) (*FileReply, error) // nil, nil: as the link below
	gets   atomic.Int32
}

func (l *scriptLink) GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error) {
	l.gets.Add(1)
	if r, err := l.answer(ctx, peer); r != nil || err != nil {
		return r, err
	}
	return l.FileTransport.GetFile(ctx, peer, q)
}

// outboundAuthor is a room of a, which only dials out, b and c, where a
// sent a file, b was shown the message and c holds no bytes.
func outboundAuthor(t *testing.T) (a, b, c *fnode, room, sha string) {
	t.Helper()
	ns := filesNet(t, "a", "b", "c")
	a, b, c = ns[0], ns[1], ns[2]
	room = fileRoom(t, a, b, c)
	_, res := a.sendFiles(room, "alice", "from behind a firewall", writeSource(t, "x.txt", "the bytes"))
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	b.f.Wait()
	a.fn.net.mu.Lock()
	a.fn.net.noInbound[a.id] = true
	a.fn.net.mu.Unlock()
	return a, b, c, room, res.Files[0].SHA384
}

func (n *fnode) wants(t *testing.T, room string) []store.FileWant {
	t.Helper()
	var ws []store.FileWant
	if err := n.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		ws, err = rd.FileWants(room)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ws
}

// The author only dials out, and another member takes longer than the
// caller waits to say it does not have the file: the want to the author is
// issued though nobody is waiting any more.
//
// Requirements: L1
func TestAnAuthorThatOnlyDialsOutIsAskedThoughTheFetchReturnedBeforeTheOthersAnswered(t *testing.T) {
	_, b, c, room, sha := outboundAuthor(t)
	open := make(chan struct{})
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(ctx context.Context, peer string) (*FileReply, error) {
		select {
		case <-open:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &FileReply{Status: 404}, nil
	}}
	// c may be asked: it read the message
	c.pullAll(room, b)
	b.mustPull(room, c.pnode, PullOpts{Offer: true})
	r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha})
	if err != nil || r.State != FetchFetching {
		t.Fatalf("while a member is asked: %+v %v", r, err)
	}
	close(open)
	b.f.Wait()
	if ws := b.wants(t, room); len(ws) != 1 || ws[0].SHA384 != sha {
		t.Fatalf("wants %+v", ws)
	}
}

// A file moving from another member does not hold back the want for the
// list of a message whose author only dials out, and is not counted as a
// failed answer, whatever the other members said.
//
// Requirements: L1
func TestAListIsWantedFromAnAuthorThatOnlyDialsOutWhileAnotherFileMoves(t *testing.T) {
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b, c)
	a.sendFiles(room, "alice", "from behind a firewall", writeSource(t, "x.txt", "the bytes"))
	b.pullAll(room, a)
	c.pullAll(room, b)
	b.mustPull(room, c.pnode, PullOpts{Offer: true})
	a.fn.net.mu.Lock()
	a.fn.net.noInbound[a.id] = true
	a.fn.net.mu.Unlock()
	release, err := b.f.tr.take(c.id, dirIn) // a file is moving from c
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	b.tickFiles()
	if ws := b.wants(t, room); len(ws) != 1 || !ws[0].List {
		t.Fatalf("wants %+v", ws)
	}
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	if len(b.f.tried) != 0 || len(b.f.soonDue) != 1 {
		t.Fatalf("%d lists counted as asked, %d retries due", len(b.f.tried), len(b.f.soonDue))
	}
}

// One candidate not asked because this machine was busy decides what
// download says, also when a later one fails.
//
// Requirements: L1
func TestABusyCandidateIsNotHiddenByTheFailureOfALaterOne(t *testing.T) {
	_, b, c, room, sha := outboundAuthor(t)
	release, err := b.f.tr.take("first", dirIn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) { return nil, errUnreachable }}
	msg := b.msgOf(t, room, sha)
	if _, err := b.f.download(context.Background(), room, msg, sha, []string{"first", c.id}); !busyHere(err) {
		t.Fatalf("download says %v", err)
	}
}

// authorOf is the other machine of a network of two.
func (n *fnode) authorOf(t *testing.T) string {
	t.Helper()
	for id := range n.fn.nodes {
		if id != n.id {
			return id
		}
	}
	t.Fatal("no other machine")
	return ""
}

func (n *fnode) msgOf(t *testing.T, room, sha string) string {
	t.Helper()
	var msgs []string
	if err := n.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		msgs, err = rd.MessagesListing(room, sha)
		return err
	}); err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	return msgs[0]
}

// A holder that says when to come back is not asked before that.
//
// Requirements: L1
func TestABusyHolderIsNotAskedBeforeTheDelayItAskedFor(t *testing.T) {
	b, room, shas, _ := slowFile(t, "later")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return &FileReply{Status: 503, RetryAfter: time.Hour}, nil
	}}
	b.f.t = l
	if r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0]}); err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	if n := l.gets.Load(); n != 1 { // busyRetry is a millisecond here, and the fetch waited a second
		t.Fatalf("asked %d times", n)
	}
	b.f.Close()
}

// A holder that stays busy is asked core.BusyTries times, then the file is
// unavailable.
//
// Requirements: L1
func TestAHolderThatStaysBusyIsGivenUpAfterBusyTries(t *testing.T) {
	b, room, shas, _ := slowFile(t, "never")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return &FileReply{Status: 429}, nil
	}}
	b.f.t = l
	r, err := b.fetch(room, "agent-b", shas[0])
	if err != nil || r.State != FetchUnavailable || l.gets.Load() != core.BusyTries {
		t.Fatalf("%+v %v after %d requests", r, err, l.gets.Load())
	}
}

// A download ends at its lifetime: its place and its slot are free again
// and no part is left.
//
// Requirements: L1
func TestADownloadEndsAtItsLifetimeAndFreesItsPlace(t *testing.T) {
	b, room, shas, g := slowFile(t, "held for ever")
	b.f.life = 200 * time.Millisecond
	if _, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0]}); err != nil {
		t.Fatal(err)
	}
	b.f.Wait()
	b.f.mu.Lock()
	left := len(b.f.pulls)
	b.f.mu.Unlock()
	b.f.tr.mu.Lock()
	slots := b.f.tr.count
	b.f.tr.mu.Unlock()
	if left != 0 || slots != 0 || b.fileStateOf(t, room, shas[0]) != FileStateNotFetched {
		t.Fatalf("%d downloads and %d slots left, state %s", left, slots, b.fileStateOf(t, room, shas[0]))
	}
	b.f.life = time.Minute
	close(g.open)
	if r, err := b.fetch(room, "agent-b", shas[0]); err != nil || r.State != FetchHere {
		t.Fatalf("asked again: %+v %v", r, err)
	}
}

// A failure of this machine's store during a download is an error, not
// "unavailable".
//
// Requirements: L1
func TestAStoreFailureDuringADownloadIsNotCalledUnavailable(t *testing.T) {
	if err := error(localError{context.DeadlineExceeded}); !isLocal(err) || !errors.Is(err, context.DeadlineExceeded) || isLocal(errHolderBusy) {
		t.Fatal("local errors are not told apart")
	}
	b, room, shas, _ := slowFile(t, "broken store")
	l := &scriptLink{FileTransport: b.f.t}
	l.answer = func(context.Context, string) (*FileReply, error) {
		b.m.st.Close() // the store fails while the holder is busy
		return &FileReply{Status: 429}, nil
	}
	b.f.t = l
	p, err := b.f.pull(room, b.msgOf(t, room, shas[0]), shas[0], b.authorOf(t))
	if err != nil {
		t.Fatal(err)
	}
	if !p.wait(context.Background(), time.Minute) || p.err == nil || p.from != "" {
		t.Fatalf("the download says err %v, from %q", p.err, p.from)
	}
}

// With no transport (networking off) a fetch dials nobody and queues a
// want, which is asked when networking is on again.
//
// Requirements: L1, N4
func TestAFetchWithoutATransportDialsNobodyAndQueuesAWant(t *testing.T) {
	b, room, shas, g := slowFile(t, "networking is off")
	b.f.t = nil
	r, err := b.fetch(room, "agent-b", shas[0])
	if err != nil || r.State != FetchComing || g.gets != 0 {
		t.Fatalf("%+v %v after %d requests", r, err, g.gets)
	}
}
