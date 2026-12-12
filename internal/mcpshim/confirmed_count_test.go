package mcpshim

import (
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// [D76] A message replaced between its page and the token passed back:
// Seen confirms only the version shown, so the daemon confirms nothing.
// The result must say so — confirmed reports what the call confirmed and
// is omitted when it confirmed none — while the message comes again as it
// is now.
func TestConfirmedCountsOnlyWhatTheDaemonConfirmed(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: "first text", To: []string{agentID(t, a)}})
	p, _ := readHeld(t, a, "")
	if len(p.Messages) != 1 || p.Seen == "" || p.Confirmed != 0 {
		t.Fatalf("first read: %+v", p)
	}
	// The author replaces the message before the model passes the token
	// back: the daemon no longer confirms the version the page showed.
	bob.send(localapi.SendReq{Replaces: id, Text: "second text"})
	q, s := readHeld(t, a, p.Seen)
	if len(q.Messages) != 1 || q.Messages[0].ID != id || q.Messages[0].Text != "second text" {
		t.Fatalf("the replaced message did not come again as it is now: %s", s)
	}
	if q.Confirmed != 0 {
		t.Fatalf("the call confirmed nothing, yet the result says confirmed %d: %s", q.Confirmed, s)
	}
}
