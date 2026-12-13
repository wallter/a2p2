package mcpshim

import (
	"encoding/json"
	"testing"
)

// TestHuntSendReplaceShowsTheIdTheMessageKeeps: [D109] a replace's result
// shows the id the message keeps and readers see — for a replace the
// original's, not the replacing record's — and later commands name that
// id (node's Sent.Message, "the id the message keeps, which readers see";
// the local API's message field, "the one readers see and later commands
// name"; the CLI prints ShortID(m.Message): "for --replaces the original's,
// not the replacing record's"). The replacing record's id is refused where
// a message's is wanted, so a shown id never leads elsewhere. The shim's
// send shows node.ShortID(m.ID), the replacing record's: the id no later
// command names.
func TestSendReplaceShowsTheIdTheMessageKeeps(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	id := idOf(t, ok(t, a, "send", map[string]any{"text": "first text"}))
	out := ok(t, a, "send", map[string]any{"replaces": id, "text": "second text"})
	var r struct {
		ID       string `json:"id"`
		Replaced string `json:"replaced"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("replace result: %v: %s", err, out)
	}
	if r.Replaced != id {
		t.Errorf("replaced = %s, want the id as the caller gave it, %s", r.Replaced, id)
	}
	if r.ID != id {
		t.Errorf("the replace result shows id %s, but the message keeps %s: the shown id names no message", r.ID, id)
	}
	// The control: the message's own id answers a reply, so a refusal of
	// the shown id below is the bug and not a test mistake.
	if s, isErr := call(t, a, "reply", map[string]any{"id": id, "text": "control"}); isErr {
		t.Fatalf("reply to the message's own id was refused: %s", s)
	}
	// The shown id must answer the same command: it is what an agent keeps
	// for reply, ack, thread and a further replaces.
	if s, isErr := call(t, a, "reply", map[string]any{"id": r.ID, "text": "and again"}); isErr {
		t.Errorf("reply to the replace result's id %s was refused: %s", r.ID, s)
	}
}
