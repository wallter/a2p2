package web

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// A room-wide question with choices that did not ask for handled reports
// is answered on the page: the reply goes and the question is confirmed
// seen, and the report that follows must not fail the answer (web.go,
// ack: "there is no report to give. That is not an error here: the reply
// and the seen mark stand, and the card goes"). When another machine
// replaces the question in between, the report must still be no error: a
// replacement carries no choices of its own and the message keeps its
// ("replaces takes only new text: the addressees, parent and choices
// stay as they were", surface_send.go), so the question the page drew
// with its choices and the person answered still offers them.
func TestAReplacedRoomWideQuestionWithChoicesDoesNotFailTheAnswer(t *testing.T) {
	e := setup(t)
	alice := e.agent(t, "alice")
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "which one?", Choices: []string{"red", "blue"}})
	if err != nil {
		t.Fatal(err)
	}
	qs := e.questions(t)
	if len(qs) != 1 || qs[0].ID != q.ID || len(qs[0].Choices) != 2 {
		t.Fatalf("the question the page drew: %+v", qs)
	}
	drawn := qs[0]
	// The page's answer, as sendAnswer and reportHandled send it: the
	// reply with the version drawn, then the question confirmed seen.
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "red", "reply_to": q.ID, "reply_version": drawn.Version}, nil); c != 200 {
		t.Fatalf("reply: %d %s", c, b)
	}
	if !e.seenOK(t, drawn) {
		t.Fatal("seen was refused")
	}
	// Before the report arrives, the author replaces the question.
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: q.ID, Text: "which one now?"}); err != nil {
		t.Fatal(err)
	}
	if qs := e.questions(t); len(qs) != 0 {
		t.Fatalf("the card is gone once answered: %+v", qs)
	}
	// The report nobody asked for: not an error, as the report before
	// the replacement is (issue8_test.go, the answer to a room-wide
	// question with choices).
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": drawn.Version}, nil); c != 200 || strings.Contains(string(b), `"error"`) {
		t.Fatalf("the report that nobody asked for must not fail the answer: %d %s", c, b)
	}
}
