package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAMessageReplacedAfterItWasReadIsMarkedEditedInTheThread(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, a)
	bob := agentID(t, b)
	id := idOf(t, ok(t, a, "send", map[string]any{"text": "first text", "to": []string{bob}}))
	if es := parseEntries(t, ok(t, b, "inbox", nil)); len(es) != 1 || es[0].Edited {
		t.Fatalf("first read: %+v", es)
	}
	ok(t, a, "send", map[string]any{"replaces": id, "text": "second text"})
	out := ok(t, b, "inbox", map[string]any{"thread": id})
	var msg bool
	for _, e := range parseEntries(t, out) {
		if e.ID == id && e.Kind == "" {
			msg = true
			if !e.Edited || e.Text != "second text" {
				t.Fatalf("thread entry %+v: want the new text marked edited", e)
			}
		}
	}
	if !msg || !strings.Contains(out, `"edited":true`) {
		t.Fatalf("no edited message in the thread: %s", out)
	}
}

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
