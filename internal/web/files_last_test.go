package web

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestThePageShowsTheReplacementOfABroadcastReplyAsABroadcast(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	bob := e.agent(t, "bob")
	parent, err := e.s.Send(e.ctx, node.SendInput{Agent: bob, Room: "team", Text: "a question"})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, ReplyTo: parent.ID, To: []string{node.Everyone}, Text: "for all"})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AskBeforeFiles(e.ctx, "team", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: reply.ID, Text: "for all, with a file", Files: []string{p}}); err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Requests) != 1 {
		t.Fatalf("requests: %+v", st.Requests)
	}
	q := st.Requests[0]
	if len(q.To) != 1 || q.To[0] != node.Everyone || q.Members != 1 || q.ReplyAuthor != "" {
		t.Fatalf("the replacement of a broadcast reply is shown as %+v", q)
	}
	e.approve(t, q)
}

func TestAReplyWithAFileSaysItGoesToTheParentsAuthor(t *testing.T) {
	t.Parallel()
	e, alice := setupFiles(t)
	bob := e.agent(t, "bob")
	parent, err := e.s.Send(e.ctx, node.SendInput{Agent: bob, Room: "team", Text: "send me the log"})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(p, []byte("a line"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.AskBeforeFiles(e.ctx, "team", true); err != nil {
		t.Fatal(err)
	}
	r, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, ReplyTo: parent.ID, Text: "here", Files: []string{p}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.To) != 1 || r.To[0].Agent != "bob" {
		t.Fatalf("to %+v", r.To)
	}
}
