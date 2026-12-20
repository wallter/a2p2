package mcpshim

import (
	"encoding/json"
	"testing"
)

func TestSendReplaceShowsTheIdTheMessageKeeps(t *testing.T) {
	t.Parallel()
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

	if s, isErr := call(t, a, "reply", map[string]any{"id": id, "text": "control"}); isErr {
		t.Fatalf("reply to the message's own id was refused: %s", s)
	}

	if s, isErr := call(t, a, "reply", map[string]any{"id": r.ID, "text": "and again"}); isErr {
		t.Errorf("reply to the replace result's id %s was refused: %s", r.ID, s)
	}
}
