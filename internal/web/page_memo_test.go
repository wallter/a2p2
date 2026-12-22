package web

import (
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The page's polls keep the last walk of the unread mail, so each change made
// between two polls is checked through the handler.
func TestTheNextPollShowsWhatChangedSinceTheLastOne(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	if n := len(e.state(t).Unread); n != 0 {
		t.Fatalf("unread %d", n)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "a post"}); err != nil {
		t.Fatal(err)
	}
	st := e.state(t)
	if len(st.Unread) != 1 || st.Unread[0].Text != "a post" {
		t.Fatalf("after a send: %+v", st.Unread)
	}
	seen := map[string]any{"room": st.Unread[0].Room, "entries": []localapi.SeenEntry{{Key: st.Unread[0].Key, Version: st.Unread[0].Version}}}
	if c, b := e.do(t, "POST", "/api/seen", seen, nil); c != 200 {
		t.Fatalf("seen: %d %s", c, b)
	}
	if n := len(e.state(t).Unread); n != 0 {
		t.Fatalf("still unread after it was marked seen: %d", n)
	}
}
