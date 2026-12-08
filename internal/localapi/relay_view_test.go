package localapi

import "testing"

// TestTheRelayMarkGoesToTheWriterOfTheTextShown (D95): relayed_by names
// the writer of the text shown. When the relay replaced another agent's
// message, the editor (changed_by) carries the mark and the author none;
// when the relay wrote the text, the author carries it.
func TestTheRelayMarkGoesToTheWriterOfTheTextShown(t *testing.T) {
	es := []Entry{
		{ID: "a1", Kind: "message", From: "claude-x@n", ChangedBy: "slack@n", FromThisMachine: true, RelayedBy: "slack"},
		{ID: "b2", Kind: "message", From: "slack@n", FromThisMachine: true, RelayedBy: "slack"},
	}
	v := ToolView(es, "")
	if len(v.Messages) != 2 {
		t.Fatalf("messages %+v", v.Messages)
	}
	ed, own := v.Messages[0], v.Messages[1]
	if ed.Person != "" || ed.ChangedByPerson != PersonRelayed+"slack" {
		t.Errorf("a relay's replacement of another's message: person %q, changed_by_person %q", ed.Person, ed.ChangedByPerson)
	}
	if own.Person != PersonRelayed+"slack" || own.ChangedByPerson != "" {
		t.Errorf("the relay's own message: person %q, changed_by_person %q", own.Person, own.ChangedByPerson)
	}
}
