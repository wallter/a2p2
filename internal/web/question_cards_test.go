package web

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestAnAnsweredRoomWideQuestionStaysGoneWhenEdited(t *testing.T) {
	t.Parallel()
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

	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "red", "reply_to": q.ID, "reply_version": drawn.Version}, nil); c != 200 {
		t.Fatalf("reply: %d %s", c, b)
	}
	if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Replaces: q.ID, Text: "which one now?"}); err != nil {
		t.Fatal(err)
	}
	if qs := e.questions(t); len(qs) != 0 {
		t.Fatalf("the card is gone once answered: %+v", qs)
	}
}

func TestARoomWideQuestionWithChoicesCanBeMarkedHandled(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	q, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "which one?", Choices: []string{"red", "blue"}})
	if err != nil {
		t.Fatal(err)
	}
	qs := e.questions(t)
	if len(qs) != 1 || qs[0].ID != q.ID {
		t.Fatalf("questions %+v", qs)
	}
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": qs[0].Version}, nil); c != 200 {
		t.Fatalf("marking handled a question that asks for no report: %d %s", c, b)
	}
	if left := e.questions(t); len(left) != 0 {
		t.Fatalf("still listed: %+v", left)
	}
}

func TestAHandledReportOnAnOrdinaryRoomWidePostIsStillRefused(t *testing.T) {
	t.Parallel()
	e := setup(t)
	alice := e.agent(t, "alice")
	m, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Text: "fyi"})
	if err != nil {
		t.Fatal(err)
	}
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": m.ID}, nil); c != 400 || !strings.Contains(string(b), "not addressed to you") {
		t.Fatalf("a report on a post that asked for none: %d %s", c, b)
	}
}
