package node

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

func TestEveryRequestKindHasItsOwnAlertText(t *testing.T) {
	t.Parallel()
	node := strings.Repeat("ab", 32)
	draft, err := json.Marshal(store.SendDraft{Agent: "planner", Text: "body", Files: []store.DraftFile{
		{Name: "a.txt"}, {Name: "evil\n\u202e.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	var cases []store.Request
	for kind, actions := range map[core.EntryKind][]string{
		core.EntryAdd:    {ActionAdmit, ActionAdmitAdmin, ActionRejoin},
		core.EntryAdmin:  {ActionPromote, ActionAdmitAdmin},
		core.EntryRemove: {ActionRemove},
	} {
		for _, a := range actions {
			cases = append(cases, store.Request{Kind: string(kind), Action: a, Room: "r_1", Node: node, Role: RoleMember})
		}
	}
	cases = append(cases,
		store.Request{Kind: store.RequestNetwork, Action: NetworkOn, Name: "0.0.0.0:7423"},
		store.Request{Kind: store.RequestSendFiles, Room: "r_1", Draft: string(draft)})
	for _, q := range cases {
		text := requestText(q, "team", nil)
		if text == q.Action+" machine "+Fingerprint(q.Node)+" in room "+display.Isolate("team")+" (r_1)" {
			t.Errorf("%s %q has no text of its own: %q", q.Kind, q.Action, text)
		}
		if again := requestText(q, "team", nil); again != text {
			t.Errorf("%s: %q then %q", q.Kind, text, again)
		}
	}
	q := cases[len(cases)-1]
	iso := func(s string) string { return display.Isolate(display.EscapeDisplay(s)) }
	want := "send a message by agent " + iso("planner") + " to room " + iso("team") + " (r_1) with files " +
		iso("a.txt") + ", " + iso("evil\n\u202e.txt")
	if got := requestText(q, "team", nil); got != want || strings.ContainsAny(got, "\n\u202e") {
		t.Errorf("file send: %q, want %q", got, want)
	}
}
