package mcpshim

import (
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestConfirmedCountsOnlyWhatTheDaemonConfirmed(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "first text", To: []string{agentID(t, a)}})
	p, _ := readHeld(t, a, "")
	if len(p.Messages) != 1 || p.Seen == "" || p.Confirmed != 0 {
		t.Fatalf("first read: %+v", p)
	}

	bob.send(localapi.SendReq{Replaces: id, Text: "second text"})
	q, s := readHeld(t, a, p.Seen)
	if len(q.Messages) != 1 || q.Messages[0].ID != id || q.Messages[0].Text != "second text" {
		t.Fatalf("the replaced message did not come again as it is now: %s", s)
	}
	if q.Confirmed != 0 {
		t.Fatalf("the call confirmed nothing, yet the result says confirmed %d: %s", q.Confirmed, s)
	}
}
