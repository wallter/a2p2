package node

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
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
	// Zero skips repeat checks but still gives the first download a second.
	start := time.Now()
	r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha})
	close(open)
	if elapsed := time.Since(start); elapsed < time.Second {
		t.Errorf("initial download wait ended after %s", elapsed)
	}
	if err != nil || r.State != FetchFetching {
		t.Fatalf("while a member is asked: %+v %v", r, err)
	}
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
// Requirements: L1
func TestAFetchWithoutATransportDialsNobodyAndQueuesAWant(t *testing.T) {
	b, room, shas, g := slowFile(t, "networking is off")
	b.f.t = nil
	r, err := b.fetch(room, "agent-b", shas[0])
	if err != nil || r.State != FetchComing || g.gets != 0 {
		t.Fatalf("%+v %v after %d requests", r, err, g.gets)
	}
}

// Part way, a holder that asks for up to core.BusyLong keeps the transfer;
// one that asks for more ends it, and leaves no part and no slot.
//
// Requirements: L1
func TestAHolderThatAsksForALongPausePartWayEndsTheTransfer(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  string
	}{{time.Second, FetchHere}, {core.BusyLong + time.Second, FetchUnavailable}} {
		b, room, shas, g := slowFile(t, "pause part way")
		close(g.open)
		l := &offsetLink{FileTransport: b.f.t, after: tc.after}
		b.f.t = l
		r, err := b.fetch(room, "agent-b", shas[0])
		if err != nil || r.State != tc.want {
			t.Fatalf("a pause of %s: %+v %v", tc.after, r, err)
		}
		b.f.Wait()
		b.f.tr.mu.Lock()
		slots := b.f.tr.count
		b.f.tr.mu.Unlock()
		if slots != 0 {
			t.Fatalf("%d slots in use", slots)
		}
		if tc.want == FetchHere {
			if l.offsets[1] != l.offsets[2] || l.offsets[1] == 0 {
				t.Fatalf("not the same part again: %v", l.offsets)
			}
			continue
		}
		if len(l.offsets) != 2 || b.fileStateOf(t, room, shas[0]) != FileStateNotFetched {
			t.Fatalf("asked at %v, state %s", l.offsets, b.fileStateOf(t, room, shas[0]))
		}
	}
}

// offsetLink answers the first GET past the first chunk with 503 and after.
type offsetLink struct {
	FileTransport
	after   time.Duration
	offsets []int64
	said    bool
}

func (l *offsetLink) GetFile(ctx context.Context, peer string, q FileGet) (*FileReply, error) {
	l.offsets = append(l.offsets, q.Offset)
	if q.Offset > 0 && !l.said {
		l.said = true
		return &FileReply{Status: 503, RetryAfter: l.after}, nil
	}
	return l.FileTransport.GetFile(ctx, peer, q)
}

// The delay a holder asked for holds for this machine's ticks too, which
// fetch what is already wanted.
//
// Requirements: L1
func TestATickDoesNotAskAHolderBeforeTheDelayItAskedFor(t *testing.T) {
	b, room, shas, _ := slowFile(t, "wanted")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return &FileReply{Status: 503, RetryAfter: time.Hour}, nil
	}}
	b.f.t = l
	if _, err := b.f.issueWant(context.Background(), store.FileWant{Room: room, Msg: b.msgOf(t, room, shas[0]), Version: b.msgOf(t, room, shas[0]),
		SHA384: shas[0], Author: b.authorOf(t), Size: 6, At: b.m.now()}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		b.tickFiles()
	}
	if n := l.gets.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

// A disk that fails while bytes arrive is this machine's failure: the
// fetch says so, not that nobody served the file.
//
// Requirements: L1
func TestADiskFailureWhileBytesArriveIsNotCalledUnavailable(t *testing.T) {
	b, room, shas, g := slowFile(t, "no room on the disk")
	close(g.open)
	blocked := b.m.st.CopyPath("blobs/" + room + "/part")
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked, nil, 0o600); err != nil { // no directory can be made here
		t.Fatal(err)
	}
	if r, err := b.fetch(room, "agent-b", shas[0]); err == nil {
		t.Fatalf("%+v, no error", r)
	}
	msg := b.msgOf(t, room, shas[0])
	var obs []store.FileObs
	if err := b.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		obs, err = rd.FileObs(room, msg, shas[0])
		return err
	}); err != nil || len(obs) != 0 {
		t.Fatalf("held against the other machine: %+v %v", obs, err)
	}
}

// Networking off, and a member once said "not yet": the want is recorded
// all the same, since no holder will be asked again.
//
// Requirements: L1
func TestAFetchWithNetworkingOffQueuesAWantThoughAMemberSaidNotYet(t *testing.T) {
	b, room, shas, _ := slowFile(t, "not yet")
	msg := b.msgOf(t, room, shas[0])
	if err := b.m.st.NoteFileObs(context.Background(), room, msg, shas[0], b.authorOf(t), store.AnswerNotYet, b.m.now()); err != nil {
		t.Fatal(err)
	}
	b.f.t = nil
	r, err := b.fetch(room, "agent-b", shas[0])
	if ws := b.wants(t, room); err != nil || r.State != FetchComing || len(ws) != 1 {
		t.Fatalf("%+v %v, wants %+v", r, err, ws)
	}
}

// A delay given to the attempt before holds for one that was already
// waiting for the slot; it is kept to for at most core.HolderDelayMax, and
// forgotten when it is over.
//
// Requirements: L1
func TestADelayAskedOfOneDownloadHoldsForTheNextOneAlreadyUnderWay(t *testing.T) {
	b, room, shas, _ := slowFile(t, "one delay")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return &FileReply{Status: 503}, nil
	}}
	b.f.t = l
	author := b.authorOf(t)
	testHook = func(p string) error {
		if p == "files:take" {
			b.f.delay(author, 1000*time.Hour)
		}
		return nil
	}
	defer func() { testHook = nil }()
	_, err := b.f.getFrom(context.Background(), room, b.msgOf(t, room, shas[0]), shas[0], author)
	if l.gets.Load() != 0 || !unasked(err) {
		t.Fatalf("asked %d times: %v", l.gets.Load(), err)
	}
	if d := b.f.delayOf(author); d > core.HolderDelayMax {
		t.Fatalf("kept to for %s", d)
	}
	b.f.mu.Lock()
	b.f.later[author] = time.Now().Add(-time.Second)
	b.f.mu.Unlock()
	b.f.dropDelays()
	if len(b.f.later) != 0 {
		t.Fatal("a delay that is over is kept")
	}
}

// What is known of a list does not depend on who is asked last: a holder
// not asked because of its delay, then one that fails, is not a failed try.
//
// Requirements: L1
func TestAFailureAfterAHolderThatWasNotAskedIsNotTheAnswer(t *testing.T) {
	b, room, shas, _ := slowFile(t, "order")
	author, msg := b.authorOf(t), b.msgOf(t, room, shas[0])
	other := strings.Repeat("ab", len(author)/2)
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return nil, errors.New("connection lost")
	}}
	b.f.delay(other, time.Minute)
	for _, order := range [][]string{{other, author}, {author, other}} {
		if _, err := b.f.download(context.Background(), room, msg, shas[0], order); !unasked(err) {
			t.Fatalf("%v", err)
		}
	}
}

// A write that fails is this machine's failure, a read that fails is the
// connection's.
//
// Requirements: L1
func TestAFailedWriteIsToldFromAFailedRead(t *testing.T) {
	failing, w := io.Pipe()
	failing.CloseWithError(errors.New("disk full")) // every write to w fails
	if _, err := io.Copy(localWriter{w}, strings.NewReader("bytes")); !isLocal(err) {
		t.Fatalf("a failed write: %v", err)
	}
	if _, err := io.Copy(localWriter{io.Discard}, iotest.ErrReader(errors.New("connection lost"))); err == nil || isLocal(err) {
		t.Fatalf("a failed read: %v", err)
	}
}

// A relay has no copy on the first check, then stalls on the retry.
// Neither sleeping between checks nor joining a download resets the clock.
func TestFetchRetriesShareOneDeadline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wait, wake time.Duration
		state      string
		gets       int32
	}{
		{"expires during poll", time.Second, 0, FetchComing, 1},
		{"expires at poll", fetchPoll, 0, FetchComing, 1},
		{"expires during retry", fetchPoll + 250*time.Millisecond, 0, FetchFetching, 2},
		{"room change", time.Second, 750 * time.Millisecond, FetchFetching, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, b, c, room, sha := outboundAuthor(t)
				c.pullAll(room, b)
				b.mustPull(room, c.pnode, PullOpts{Offer: true})
				open := make(chan struct{})
				finished := make(chan error, 1)
				link := &scriptLink{FileTransport: b.f.t}
				link.answer = func(ctx context.Context, peer string) (*FileReply, error) {
					if link.gets.Load() > 1 {
						select {
						case <-open:
						case <-ctx.Done():
						}
						finished <- ctx.Err()
					}
					return &FileReply{Status: 404}, nil
				}
				b.f.t = link
				if tc.wake > 0 {
					time.AfterFunc(tc.wake, func() { b.m.wakes.touch(room) })
				}
				start := time.Now()
				ctx, cancel := context.WithCancel(t.Context())
				o := FetchOpts{Agent: "agent-b", SHA384: sha, Wait: tc.wait}
				r, err := b.f.fetchWaiting(ctx, o)
				elapsed := time.Since(start)
				cancel()
				synctest.Wait()
				close(open)
				b.f.Wait()
				if err != nil || r.State != tc.state || link.gets.Load() != tc.gets || elapsed != tc.wait {
					t.Fatalf("state=%s err=%v requests=%d elapsed=%v want=%+v", r.State, err, link.gets.Load(), elapsed, tc)
				}
				if tc.gets == 2 {
					if err := <-finished; err != nil {
						t.Fatalf("caller cancelled the background download: %v", err)
					}
				}
				expired := fetchWait{deadline: start, pending: r}
				if got, err := b.f.fetch(t.Context(), o, &expired); err != nil || got.State != r.State || link.gets.Load() != tc.gets {
					t.Fatalf("expired retry: state=%s err=%v requests=%d", got.State, err, link.gets.Load())
				}
			})
		})
	}
}

// A request without a room still needs to hear about the upload if it
// finishes after the last check but before the caller starts waiting.
func TestFetchObservesUploadBetweenCheckAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, _, room, sha := outboundAuthor(t)
		uploads := 0
		hook(t, "files:pending", func() error {
			uploads++
			a.pullAll(room, b)
			return nil
		})
		r, err := b.f.fetchWaiting(t.Context(), FetchOpts{Agent: "agent-b", SHA384: sha, Wait: time.Second})
		if err != nil || r.State != FetchHere || uploads != 1 {
			t.Fatalf("fetch after %d uploads: %+v %v", uploads, r, err)
		}
		if data, err := os.ReadFile(r.Path); err != nil || core.SHA384Hex(data) != sha {
			t.Fatalf("wrong copy after upload: %v", err)
		}
	})
}

// Queuing a want wakes the author's pull. It must not make the waiting
// reader immediately ask a relay that just said it has no copy.
func TestFetchIgnoresItsOwnWant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b, c, room, sha := outboundAuthor(t)
		c.pullAll(room, b)
		b.mustPull(room, c.pnode, PullOpts{Offer: true})
		link := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
			return &FileReply{Status: 404}, nil
		}}
		b.f.t = link
		time.AfterFunc(250*time.Millisecond, func() { b.m.wakes.touch("other") })
		r, err := b.f.fetchWaiting(t.Context(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha, Wait: time.Second})
		if err != nil || r.State != FetchComing || link.gets.Load() != 1 {
			t.Fatalf("state=%s err=%v requests=%d", r.State, err, link.gets.Load())
		}
	})
}
