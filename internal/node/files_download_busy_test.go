package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestABusyCandidateIsNotHiddenByTheFailureOfALaterOne(t *testing.T) {
	t.Parallel()
	_, b, c, room, sha := outboundAuthor(t)
	release, err := b.f.tr.take("first", dirIn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) { return nil, errUnreachable }}
	msg := b.msgOf(t, room, sha)
	if _, err := b.f.download(context.Background(), room, msg, sha, []string{"first", c.id}); !busyHere(err) {
		t.Fatalf("download says %v", err)
	}
}

func TestABusyHolderIsNotAskedBeforeTheDelayItAskedFor(t *testing.T) {
	t.Parallel()
	b, room, shas, _ := slowFile(t, "later")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
		return &wire.FileReply{Status: 503, RetryAfter: time.Hour}, nil
	}}
	b.f.t = l
	if r, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: shas[0]}); err != nil || r.State != FetchFetching {
		t.Fatalf("%+v %v", r, err)
	}
	if n := l.gets.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
	b.f.Close()
}

func TestAHolderThatStaysBusyIsGivenUpAfterBusyTries(t *testing.T) {
	t.Parallel()
	b, room, shas, _ := slowFile(t, "never")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
		return &wire.FileReply{Status: 429}, nil
	}}
	b.f.t = l
	r, err := b.fetch(room, "agent-b", shas[0])
	if err != nil || r.State != FetchUnavailable || l.gets.Load() != core.BusyTries {
		t.Fatalf("%+v %v after %d requests", r, err, l.gets.Load())
	}
}

func TestAHolderThatAsksForALongPausePartWayEndsTheTransfer(t *testing.T) {
	t.Parallel()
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

type offsetLink struct {
	wire.FileTransport
	after   time.Duration
	offsets []int64
	said    bool
}

func (l *offsetLink) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	l.offsets = append(l.offsets, q.Offset)
	if q.Offset > 0 && !l.said {
		l.said = true
		return &wire.FileReply{Status: 503, RetryAfter: l.after}, nil
	}
	return l.FileTransport.GetFile(ctx, peer, q)
}

func TestATickDoesNotAskAHolderBeforeTheDelayItAskedFor(t *testing.T) {
	t.Parallel()
	b, room, shas, _ := slowFile(t, "wanted")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
		return &wire.FileReply{Status: 503, RetryAfter: time.Hour}, nil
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

func TestADelayAskedOfOneDownloadHoldsForTheNextOneAlreadyUnderWay(t *testing.T) {
	t.Parallel()
	b, room, shas, _ := slowFile(t, "one delay")
	l := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
		return &wire.FileReply{Status: 503}, nil
	}}
	b.f.t = l
	author := b.authorOf(t)
	b.m.testHook = func(p string) error {
		if p == "files:take" {
			b.f.delay(author, 1000*time.Hour)
		}
		return nil
	}
	defer func() { b.m.testHook = nil }()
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

func TestAFailureAfterAHolderThatWasNotAskedIsNotTheAnswer(t *testing.T) {
	t.Parallel()
	b, room, shas, _ := slowFile(t, "order")
	author, msg := b.authorOf(t), b.msgOf(t, room, shas[0])
	other := strings.Repeat("ab", len(author)/2)
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
		return nil, errors.New("connection lost")
	}}
	b.f.delay(other, time.Minute)
	for _, order := range [][]string{{other, author}, {author, other}} {
		if _, err := b.f.download(context.Background(), room, msg, shas[0], order); !unasked(err) {
			t.Fatalf("%v", err)
		}
	}
}
