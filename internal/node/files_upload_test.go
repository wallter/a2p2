package node

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAReaderThatListensGetsAFileFromAnOutboundOnlyAuthorByUpload(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	a.net.noInbound[a.id] = true
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "from behind a wall", writeSource(t, "w.txt", "uploaded bytes"))
	sha := res.Files[0].SHA384
	a.pullAll(room, b)
	b.tickFiles()
	a.pullAll(room, b)
	if !listHere(t, b, room, msg) {
		t.Fatal("the list did not come by upload")
	}
	b.inbox(room, "agent-b")
	r, err := b.fetch(room, "agent-b", sha)
	if err != nil || r.State != FetchComing {
		t.Fatalf("first fetch %+v %v", r, err)
	}
	a.pullAll(room, b)
	r, err = b.fetch(room, "agent-b", sha)
	if err != nil || r.State != FetchHere {
		t.Fatalf("second fetch %+v %v", r, err)
	}
	for _, p := range b.fn.puts {
		if p[0] != a.id {
			t.Fatalf("an upload from %s, not the author", p[0])
		}
	}
}

func TestInARoomWithOneListenerAFileFromAnOutboundOnlyAuthorReachesAnOutboundOnlyReader(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	a.net.noInbound[a.id] = true
	a.net.noInbound[c.id] = true
	room := fileRoom(t, a, b, c)
	_, res := a.sendFiles(room, "alice", "for c", writeSource(t, "c.txt", "carried bytes"))
	sha := res.Files[0].SHA384
	a.pullAll(room, b)
	b.tickFiles()
	a.pullAll(room, b)
	c.pullAll(room, b)
	c.tickFiles()
	c.inbox(room, "agent-c")
	r, err := c.fetch(room, "agent-c", sha)
	if err != nil || r.State != FetchComing {
		t.Fatalf("c asks: %+v %v", r, err)
	}
	a.pullAll(room, b)
	r, err = c.fetch(room, "agent-c", sha)
	if err != nil || r.State != FetchHere || r.From != b.id {
		t.Fatalf("c asks again: %+v %v", r, err)
	}
}

func TestWithCarryOffTheListenerAnswersNotHeldAndTheFileStaysUnavailable(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	a.net.noInbound[a.id] = true
	a.net.noInbound[c.id] = true
	room := fileRoom(t, a, b, c)
	if err := b.st.SetFileMode(context.Background(), room, store.FilesOff); err != nil {
		t.Fatal(err)
	}
	_, res := a.sendFiles(room, "alice", "for c", writeSource(t, "c.txt", "not carried"))
	a.pullAll(room, b)
	b.tickFiles()
	a.pullAll(room, b)
	c.pullAll(room, b)
	c.tickFiles()
	c.inbox(room, "agent-c")
	r, err := c.fetch(room, "agent-c", res.Files[0].SHA384)
	if err != nil || r.State == FetchHere || r.State == FetchComing && len(r.Holders) > 0 && r.Holders[0].Answer == store.AnswerNotYet {
		t.Fatalf("c asks: %+v %v", r, err)
	}
	a.pullAll(room, b)
	if heldFor(t, b, room, res.Files[0].SHA384, r.Message) != "" {
		t.Fatal("a listener with carry off holds the file")
	}
}

func TestAnUploadNobodyAskedForIsRefused(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "unasked"))
	b.pullAll(room, a)
	sha := res.Files[0].SHA384
	_, err := b.f.ServePut(context.Background(), a.id, wire.FilePut{Room: room, Msg: msg, SHA384: sha, Offset: 0, Length: 4, Total: 7},
		strings.NewReader("unas"))
	if err != wire.ErrNotHeldFile {
		t.Fatalf("an upload nobody asked for: %v", err)
	}
	if heldFor(t, b, room, sha, msg) != "" {
		t.Fatal("stored bytes nobody asked for")
	}
}

func TestAnUploadFromAMachineThatIsNotTheAuthorIsRefused(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	a.net.noInbound[a.id] = true
	room := fileRoom(t, a, b, c)
	msg, _ := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "listed"))
	a.pullAll(room, b)
	b.tickFiles()
	var w store.FileWant
	_ = b.st.View(context.Background(), func(rd *store.Reader) (err error) {
		ws, err := rd.FileWants(room)
		if len(ws) == 1 {
			w = ws[0]
		}
		return err
	})
	if w.Author != a.id {
		t.Fatalf("want %+v", w)
	}
	man := "{}"
	if _, err := b.f.ServePut(context.Background(), c.id, wire.FilePut{Room: room, Msg: msg, SHA384: w.SHA384, Length: int64(len(man)),
		Total: int64(len(man))}, strings.NewReader(man)); err != wire.ErrNotHeldFile {
		t.Fatalf("an upload from a member that is not the author: %v", err)
	}
}

func TestAWantGoesOnlyToTheMessagesAuthorNeverToAnotherHolder(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	a.net.noInbound[a.id] = true
	a.net.noInbound[c.id] = true
	room := fileRoom(t, a, b, c)
	a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "wanted"))
	a.pullAll(room, b)
	c.pullAll(room, b)
	b.tickFiles()
	var sent []*wire.PullResponse
	b.net.tamper = func(from, to string, resp *wire.PullResponse) {
		if len(resp.Want) > 0 {
			sent = append(sent, resp)
			if to != a.id && from != a.id {
				t.Errorf("a want to %s, from %s", to, from)
			}
		}
	}
	c.pullAll(room, b)
	a.pullAll(room, b)
	if len(sent) == 0 {
		t.Fatal("no want went to the author")
	}
}

func TestEveryNotHeldAnswerIsTheSameBytes(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b, c)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "only for b"))
	sha := res.Files[0].SHA384
	other := strings.Repeat("e", 96)
	ctx := context.Background()

	b.pullAll(room, a)
	for name, q := range map[string]wire.FileGet{
		"unknown hash":    {Room: room, Msg: msg, SHA384: other},
		"unknown message": {Room: room, Msg: strings.Repeat("1", 64), SHA384: sha},
		"not held here":   {Room: room, Msg: msg, SHA384: sha},
	} {
		srv := b.f
		if name != "not held here" {
			srv = a.f
		}
		if err := b.f.carryOffFor(ctx, room, srv); err != nil {
			t.Fatal(err)
		}
		_, err := srv.ServeGet(ctx, c.id, q)
		if err != wire.ErrNotHeldFile {
			t.Errorf("%s: %v", name, err)
		}
	}
	body, _ := json.Marshal(wire.ErrNotHeldFile)
	if string(body) != `{"error":"not_held"}` {
		t.Fatalf("404 body %s", body)
	}
}
