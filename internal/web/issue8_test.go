package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestThePageAnswersAtAnyLoopbackAddressButNotAtANameOrAnOutsideAddress(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for host, want := range map[string]int{
		"127.0.0.2:47410": 200, "127.1.2.3": 200, "[::1]:47410": 200, "localhost:47410": 200,
		"evil.example": 403, "127.0.0.1.evil.example": 403, "192.168.1.5:47410": 403, "0.0.0.0:47410": 403,
	} {
		if c, b := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Host = host }); c != want {
			t.Errorf("Host %q: %d, want %d: %s", host, c, want, b)
		}
	}
}

func TestAnAnswerToARoomWideQuestionWithChoicesAndNoHandledRequestSucceeds(t *testing.T) {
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
	if !e.seenOK(t, qs[0]) {
		t.Fatal("seen was refused")
	}
	if c, b := e.do(t, "POST", "/api/send", map[string]any{"text": "red", "reply_to": q.ID, "reply_version": qs[0].Version}, nil); c != 200 {
		t.Fatalf("reply: %d %s", c, b)
	}
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": q.ID, "version": qs[0].Version}, nil); c != 200 || strings.Contains(string(b), `"error"`) {
		t.Fatalf("the report that nobody asked for must not fail the answer: %d %s", c, b)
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
	if c, b := e.do(t, "POST", "/api/ack", map[string]any{"id": m.ID}, nil); c != 400 || !strings.Contains(string(b), "did not ask for handled reports") {
		t.Fatalf("a report on a post that asked for none: %d %s", c, b)
	}
}
