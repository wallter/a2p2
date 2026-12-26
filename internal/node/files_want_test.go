package node

import (
	"context"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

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

func TestAnAuthorThatOnlyDialsOutIsAskedThoughTheFetchReturnedBeforeTheOthersAnswered(t *testing.T) {
	t.Parallel()
	_, b, c, room, sha := outboundAuthor(t)
	open := make(chan struct{})
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(ctx context.Context, peer string) (*wire.FileReply, error) {
		select {
		case <-open:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &wire.FileReply{Status: 404}, nil
	}}

	c.pullAll(room, b)
	b.mustPull(room, c.pnode, PullOpts{Offer: true})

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

func TestAListIsWantedFromAnAuthorThatOnlyDialsOutWhileAnotherFileMoves(t *testing.T) {
	t.Parallel()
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
	release, err := b.f.tr.take(c.id, dirIn)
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

func TestAFetchWithoutATransportDialsNobodyAndQueuesAWant(t *testing.T) {
	t.Parallel()
	b, room, shas, g := slowFile(t, "networking is off")
	b.f.t = nil
	r, err := b.fetch(room, "agent-b", shas[0])
	if err != nil || r.State != FetchComing || g.gets != 0 {
		t.Fatalf("%+v %v after %d requests", r, err, g.gets)
	}
}

func TestAFetchWithNetworkingOffQueuesAWantThoughAMemberSaidNotYet(t *testing.T) {
	t.Parallel()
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

func TestFetchObservesUploadBetweenCheckAndWait(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a, b, _, room, sha := outboundAuthor(t)
		uploads := 0
		hook(t, b.m, "files:pending", func() error {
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

func TestFetchIgnoresItsOwnWant(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		_, b, c, room, sha := outboundAuthor(t)
		c.pullAll(room, b)
		b.mustPull(room, c.pnode, PullOpts{Offer: true})
		link := &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*wire.FileReply, error) {
			return &wire.FileReply{Status: 404}, nil
		}}
		b.f.t = link
		time.AfterFunc(250*time.Millisecond, func() { b.m.wakes.touch("other") })
		r, err := b.f.fetchWaiting(t.Context(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha, Wait: time.Second})
		if err != nil || r.State != FetchComing || link.gets.Load() != 1 {
			t.Fatalf("state=%s err=%v requests=%d", r.State, err, link.gets.Load())
		}
	})
}
