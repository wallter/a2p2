package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// waitingSends is how many sends with files wait for n's person.
func (n *fnode) waitingSends() int {
	n.t.Helper()
	qs, err := n.st.Requests(context.Background(), "", store.RequestPending)
	if err != nil {
		n.t.Fatal(err)
	}
	return len(qs)
}

// ask is RequestSend of one file by alice, replacing the message replaces.
func (n *fnode) ask(room, replaces, path string) FileSendResult {
	n.t.Helper()
	n.tick()
	r, err := n.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "see " + filepath.Base(path)}, Replaces: replaces, Files: []string{path}})
	if err != nil {
		n.t.Fatal(err)
	}
	return r
}

// Requirements: L1, P3 (D102): an agent's file goes out as its messages do,
// a replacement too, the other computer gets the bytes, and nothing waits
// for the person. Where the person wants to be asked, it waits again.
func TestAnAgentsFileGoesOutAsAMessageDoesUnlessThePersonWantsToBeAsked(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	a.askFirst(room, false)
	res := a.ask(room, "", writeSource(t, "report.txt", "the report"))
	if res.State != RequestSent || res.Message == "" || a.waitingSends() != 0 {
		t.Fatalf("sent: %+v, %d waiting", res, a.waitingSends())
	}
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	if r, err := b.fetch(room, "agent-b", core.SHA384Hex([]byte("the report"))); err != nil || r.State != FetchHere {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	if r := a.ask(room, res.Message, writeSource(t, "report2.txt", "the second report")); r.State != RequestSent {
		t.Fatalf("a replacement: %+v", r)
	}
	a.askFirst(room, true)
	n := len(a.records(room))
	if r := a.ask(room, "", writeSource(t, "third.txt", "third")); r.State != "waiting" || r.Message != "" || a.waitingSends() != 1 || len(a.records(room)) != n {
		t.Fatalf("with ask first: %+v, %d waiting", r, a.waitingSends())
	}
}

// A person who wants to be asked while a send is being published is asked:
// the setting is read in the transaction that writes the message.
func TestAskingFirstSetWhileAFileIsBeingPublishedStopsIt(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	testHook = func(p string) error {
		if p == "files:publish" {
			a.askFirst(room, true)
		}
		return nil
	}
	t.Cleanup(func() { testHook = nil })
	if r := a.ask(room, "", writeSource(t, "x.txt", "x")); r.State != "waiting" || len(a.records(room)) != 0 || a.waitingSends() != 1 {
		t.Fatalf("%+v, %d records", r, len(a.records(room)))
	}
}

// A file that looks as if it held a secret waits for the person, by its
// name, the directory it is in or, copied elsewhere, what it starts with;
// the request says why, and the person's approval still sends it.
func TestAFileThatLooksLikeASecretWaitsForThePerson(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	dir := filepath.Join(t.TempDir(), ".ssh")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	inSSH := filepath.Join(dir, "config")
	if err := os.WriteFile(inSSH, []byte("Host x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{inSSH, writeSource(t, ".env.local", "A=1"), writeSource(t, "Server.PEM", "x"),
		writeSource(t, "notes.txt", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc")} {
		r := a.ask(room, "", p)
		if r.State != "waiting" {
			t.Fatalf("%s went out: %+v", p, r)
		}
		q, err := a.st.GetRequest(context.Background(), r.Request)
		if err != nil {
			t.Fatal(err)
		}
		v, err := (&Surface{m: a.m, r: a.r}).Describe(context.Background(), q)
		if err != nil || !strings.Contains(v.Warning, filepath.Base(p)) || !strings.Contains(v.Warning, "secret") {
			t.Fatalf("%s: the person is told %q, %v", p, v.Warning, err)
		}
		if c, err := a.f.ApproveSend(context.Background(), r.Request, r.Terms); err != nil || c.State != store.RequestApproved {
			t.Fatalf("approve: %+v %v", c, err)
		}
	}
	for _, p := range []string{"environment.txt", "keys.go", "ssh.md"} {
		if r := a.ask(room, "", writeSource(t, p, p)); r.State != RequestSent {
			t.Fatalf("%s waits: %+v", p, r)
		}
	}
}

// What agents sent with nobody asked is listed for the person until they
// have seen it; what they approved themselves is not, and the sender's
// inbox does not repeat what the send answered.
func TestWhatWentOutAloneIsListedUntilThePersonHasSeenIt(t *testing.T) {
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	ctx, s := context.Background(), &Surface{m: a.m, r: a.r}
	a.sendFiles(room, "alice", "approved", writeSource(t, "approved.txt", "1"))
	a.askFirst(room, false)
	r := a.ask(room, "", writeSource(t, "alone.txt", "22"))
	xs, err := s.SentAlone(ctx)
	if err != nil || len(xs) != 1 || xs[0].Message != r.Message || xs[0].Agent != "alice" || xs[0].RoomLabel != "team" ||
		len(xs[0].Files) != 1 || xs[0].Files[0].Name != "alone.txt" || xs[0].Files[0].Size != 2 {
		t.Fatalf("%+v %v", xs, err)
	}
	if err := s.SeenSentAlone(ctx, []string{r.Request, "q_none"}); err != nil {
		t.Fatal(err)
	}
	if xs, err := s.SentAlone(ctx); err != nil || len(xs) != 0 {
		t.Fatalf("after it was seen: %+v %v", xs, err)
	}
}
