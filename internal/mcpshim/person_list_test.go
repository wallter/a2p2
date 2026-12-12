package mcpshim

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// The result of send and reply tells an agent that addressing the person on
// this machine puts a lasting item on the person's "Needs you" list. Said
// only of this machine's person: not of a room-wide message, not of
// ask_human (whose purpose is to ask), not of a person of another machine.

func noteOf(t *testing.T, out string) string {
	t.Helper()
	var r struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	return r.Note
}

func TestSendToThisMachinesPersonSaysItStaysOnTheNeedsYouList(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	b := connect(t, c, "bob")
	for _, to := range [][]string{{"human"}, {"human", agentID(t, b)}} {
		if n := noteOf(t, ok(t, a, "send", map[string]any{"text": "look", "to": to})); !strings.Contains(n, needsYouNote) {
			t.Errorf("send to %v: note %q lacks %q", to, n, needsYouNote)
		}
	}
	// A reply addressed to the person (the person wrote the message) says it too.
	var st localapi.Status
	if err := c.Call(context.Background(), "status", nil, &st); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(context.Background(), "send", localapi.SendReq{Agent: st.Human, Text: "from the person"}, nil); err != nil {
		t.Fatal(err)
	}
	var in localapi.InboxResp
	if err := c.Call(context.Background(), "inbox", localapi.InboxReq{Agent: st.Human}, &in); err != nil {
		t.Fatal(err)
	}
	es := parseEntries(t, ok(t, b, "inbox", nil))
	if len(es) == 0 {
		t.Fatal("bob reads no message to reply to")
	}
	if n := noteOf(t, ok(t, b, "reply", map[string]any{"id": es[len(es)-1].ID, "text": "answer", "to": []string{"human"}})); !strings.Contains(n, needsYouNote) {
		t.Errorf("reply to the person: note %q", n)
	}
}

func TestSendNotToThisMachinesPersonDoesNotSayItStaysOnTheNeedsYouList(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	bob := agentID(t, connect(t, c, "bob"))
	if n := noteOf(t, ok(t, a, "send", map[string]any{"text": "all"})); strings.Contains(n, "Needs you") {
		t.Errorf("room-wide send: %q", n)
	}
	if n := noteOf(t, ok(t, a, "send", map[string]any{"text": "to bob", "to": []string{bob}})); strings.Contains(n, "Needs you") {
		t.Errorf("send to an agent: %q", n)
	}
	if n := noteOf(t, ok(t, a, "ask_human", map[string]any{"question": "deploy?"})); strings.Contains(n, "Needs you") {
		t.Errorf("ask_human: %q", n)
	}
}

func TestOnlyThisMachinesPersonIsTheOneTheNoteNames(t *testing.T) {
	self := strings.Repeat("ab", 32)
	short := self[:8]
	for _, x := range []struct {
		to   []string
		want bool
	}{
		{[]string{"human@" + short}, true},
		{[]string{"human@" + self}, true},
		{[]string{"x@1", "human@" + short}, true},
		{[]string{"human@1a2b3c4d"}, false},                    // another machine's person
		{[]string{"human@" + strings.Repeat("cd", 32)}, false}, // another machine's, in full
		{[]string{"Human@" + short}, false},                    // an agent labelled like the person
		{[]string{"alice@" + short}, false},
		{nil, false},
	} {
		if got := addressesThisPerson(x.to, self); got != x.want {
			t.Errorf("to %v: %v, want %v", x.to, got, x.want)
		}
	}
	if addressesThisPerson([]string{"human@" + short}, "") {
		t.Error("with this machine's key unknown nothing is claimed")
	}
}
