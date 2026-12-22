package mcpshim

import (
	"strings"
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
	if len(q.Messages) != 1 || q.Messages[0].ID != id || !strings.Contains(s, `"kind":"replaced"`) || q.Messages[0].Text != "second text" || q.Confirmed != 1 {
		t.Fatalf("the first text is read, and its edit comes as a notice: %s", s)
	}

	// Another session confirms it first, so this one's token confirms nothing.
	b := connect(t, c, "alice")
	r, _ := readHeld(t, b, "")
	readHeld(t, b, r.Seen)
	if q, s = readHeld(t, a, q.Seen); q.Confirmed != 0 {
		t.Fatalf("the call confirmed nothing, yet the result says confirmed %d: %s", q.Confirmed, s)
	}
}
