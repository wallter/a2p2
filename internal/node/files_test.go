package node

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func filesNet(t *testing.T, names ...string) []*fnode {
	t.Helper()
	clock := lclock()
	net := newMemNet()
	fn := newMemFiles(net)
	var out []*fnode
	for _, n := range names {
		out = append(out, newFNode(t, net, fn, n, clock))
	}
	return out
}

func entryOf(t *testing.T, es []Entry, id string) Entry {
	t.Helper()
	for _, e := range es {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("no entry %s in %+v", id, es)
	return Entry{}
}

func listHere(t *testing.T, n *fnode, room, rec string) bool {
	t.Helper()
	var ok bool
	if err := n.st.View(context.Background(), func(rd *store.Reader) (err error) {
		_, ok, err = rd.FileSet(room, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ok
}

func heldFor(t *testing.T, n *fnode, room, sha, msg string) string {
	t.Helper()
	var how string
	if err := n.st.View(context.Background(), func(rd *store.Reader) (err error) {
		how, err = rd.HeldFor(room, sha, msg)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return how
}

func TestAFileIsSentOnlyAfterAPersonApprovesTheBytesStagedWhenTheAgentAsked(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	src := writeSource(t, "report.txt", "the first bytes")
	res, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see the file"}, Files: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != "waiting" || len(res.Files) != 1 || res.Files[0].Name != "report.txt" {
		t.Fatalf("asked: %+v", res)
	}
	if n := len(a.records(room)); n != 0 {
		t.Fatalf("%d records before approval", n)
	}

	if err := os.WriteFile(src, []byte("other bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := a.f.ApproveSend(context.Background(), res.Request, res.Terms)
	if err != nil || c.State != store.RequestApproved {
		t.Fatalf("%+v %v", c, err)
	}
	if how := heldFor(t, a, room, core.SHA384Hex([]byte("the first bytes")), c.Entry); how != store.HowSent {
		t.Fatalf("held %q", how)
	}
	rs := a.records(room)
	if len(rs) != 1 || rs[0].Fields().Files == "" {
		t.Fatalf("records %+v", rs)
	}

	if _, err := a.f.ApproveSend(context.Background(), res.Request, res.Terms); err == nil {
		t.Fatal("approved twice")
	}
}

func TestASendWithFilesIsApprovedOnlyWithTheTermsShown(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	res, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "x"},
		Files: []string{writeSource(t, "a.bin", "bytes")}})
	if err != nil {
		t.Fatal(err)
	}
	var ue *UserError
	if _, err := a.r.Confirm(context.Background(), res.Request, true, ConfirmOpts{}); !errors.As(err, &ue) || ue.Code != ErrorTermsChanged {
		t.Fatalf("approved without terms: %v", err)
	}
	for _, terms := range []string{"", strings.Repeat("0", 96)} {
		if _, err := a.f.ApproveSend(context.Background(), res.Request, terms); !errors.As(err, &ue) || ue.Code != ErrorTermsChanged {
			t.Fatalf("approved with terms %q: %v", terms, err)
		}
	}
	if q, err := a.m.st.GetRequest(context.Background(), res.Request); err != nil || q.State != store.RequestPending {
		t.Fatalf("a refused approval decided the request: %+v %v", q, err)
	}
	if n := len(a.records(room)); n != 0 {
		t.Fatalf("%d records after refused approvals", n)
	}
	if c, err := a.f.ApproveSend(context.Background(), res.Request, res.Terms); err != nil || c.State != store.RequestApproved {
		t.Fatalf("%+v %v", c, err)
	}
	_ = b
}

func TestADeclinedSendWritesNothingAndRemovesItsStaging(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	res, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "x"},
		Files: []string{writeSource(t, "a.bin", "bytes")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, approve := range []bool{true, false} {
		if _, err := a.r.Confirm(context.Background(), res.Request, approve, ConfirmOpts{}); !errors.Is(err, errSendNeedsTerms) {
			t.Fatalf("Rooms.Confirm approve=%v decided a send with files: %v", approve, err)
		}
	}
	if c, err := a.f.declineSend(context.Background(), res.Request); err != nil || c.State != store.RequestDeclined {
		t.Fatalf("%+v %v", c, err)
	}
	if len(a.records(room)) != 0 {
		t.Fatal("a declined send wrote a record")
	}
	if _, err := os.Stat(a.st.CopyPath("blobs/.staging/" + res.Request)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging left: %v", err)
	}
}

func TestAReaderGetsTheListAtOnceAndTheBytesOnlyWhenItsAgentAsks(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	data := "0123456789abcdef-file"
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "data.csv", data))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	e := entryOf(t, b.inbox(room, "agent-b"), msg)
	if !e.FilesPending {
		t.Fatalf("before the list: %+v", e)
	}
	b.tickFiles()
	if !listHere(t, b, room, msg) {
		t.Fatal("the list did not come after the pull")
	}
	if how := heldFor(t, b, room, sha, msg); how != "" {
		t.Fatal("bytes came without an agent asking")
	}
	e = entryOf(t, b.inbox(room, "agent-b"), msg)
	if len(e.Files) != 1 || e.Files[0].SHA384 != sha || e.Files[0].Name != "data.csv" || e.Files[0].State != FileStateNotFetched {
		t.Fatalf("entry files %+v", e.Files)
	}
	r, err := b.fetch(room, "agent-b", sha)
	if err != nil || r.State != FetchHere {
		t.Fatalf("fetch %+v %v", r, err)
	}
	if got, _ := os.ReadFile(r.Path); string(got) != data {
		t.Fatalf("copy holds %q", got)
	}
	if r.From != a.id {
		t.Fatalf("from %s", r.From)
	}
	e = entryOf(t, b.inbox(room, "agent-b"), msg)
	if e.Files[0].State != FileStateHere {
		t.Fatalf("after fetch %+v", e.Files)
	}
}

func TestAnAgentMayNotFetchAFileItWasNotShown(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	_, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "secret-ish"))
	b.pullAll(room, a)
	b.tickFiles()
	if _, err := b.fetch(room, "agent-b", res.Files[0].SHA384); err == nil {
		t.Fatal("fetched a file of a message the agent was not shown")
	}
}

func TestWithdrawDeletesAFileItsListAndAnyPartOrCopyOnEveryMachineThatLearnsOfIt(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "withdraw me"))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	r, err := b.fetch(room, "agent-b", sha)
	if err != nil || r.State != FetchHere {
		t.Fatalf("%+v %v", r, err)
	}
	a.tick()
	if _, err := a.m.Withdraw(context.Background(), room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	if heldFor(t, a, room, sha, msg) != "" {
		t.Fatal("the author kept the bytes")
	}
	b.pullAll(room, a)
	if heldFor(t, b, room, sha, msg) != "" {
		t.Fatal("the reader kept the bytes")
	}
	if _, err := os.Stat(r.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the agent's copy survived the withdraw")
	}
	g, err := b.f.Fetch(context.Background(), FetchOpts{Agent: "agent-b", Room: room, SHA384: sha, Message: msg})
	if err != nil || g.State != FetchGone || g.Reason != "withdrawn" {
		t.Fatalf("after withdraw %+v %v", g, err)
	}
}
