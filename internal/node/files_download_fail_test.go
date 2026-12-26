package node

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestADownloadEndsAtItsLifetimeAndFreesItsPlace(t *testing.T) {
	t.Parallel()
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

func TestAStoreFailureDuringADownloadIsNotCalledUnavailable(t *testing.T) {
	t.Parallel()
	if err := error(localError{context.DeadlineExceeded}); !isLocal(err) || !errors.Is(err, context.DeadlineExceeded) || isLocal(errHolderBusy) {
		t.Fatal("local errors are not told apart")
	}
	b, room, shas, _ := slowFile(t, "broken store")
	l := &scriptLink{FileTransport: b.f.t}
	l.answer = func(context.Context, string) (*wire.FileReply, error) {
		b.m.st.Close()
		return &wire.FileReply{Status: 429}, nil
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

func TestADiskFailureWhileBytesArriveIsNotCalledUnavailable(t *testing.T) {
	t.Parallel()
	b, room, shas, g := slowFile(t, "no room on the disk")
	close(g.open)
	blocked := b.m.st.CopyPath("blobs/" + room + "/part")
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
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

func TestAFailedWriteIsToldFromAFailedRead(t *testing.T) {
	t.Parallel()
	failing, w := io.Pipe()
	failing.CloseWithError(errors.New("disk full"))
	if _, err := io.Copy(localWriter{w}, strings.NewReader("bytes")); !isLocal(err) {
		t.Fatalf("a failed write: %v", err)
	}
	if _, err := io.Copy(localWriter{io.Discard}, iotest.ErrReader(errors.New("connection lost"))); err == nil || isLocal(err) {
		t.Fatalf("a failed read: %v", err)
	}
}

func TestFetchRetriesShareOneDeadline(t *testing.T) {
	t.Parallel()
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
				link.answer = func(ctx context.Context, peer string) (*wire.FileReply, error) {
					if link.gets.Load() > 1 {
						select {
						case <-open:
						case <-ctx.Done():
						}
						finished <- ctx.Err()
					}
					return &wire.FileReply{Status: 404}, nil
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
