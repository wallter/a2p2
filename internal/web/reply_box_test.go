package web

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

type replyBoxShown struct {
	Cards   []string `json:"cards"`
	Outcome string   `json:"outcome"`
	Retries []string `json:"retries"`
	Draft   string   `json:"draft"`
	Resend  string   `json:"resend"`
}

type replyBoxSpec struct {
	ReplyTo          string `json:"replyTo"`
	EditBeforeAnswer bool   `json:"editBeforeAnswer,omitempty"`
	Answering        bool   `json:"answering,omitempty"`
	FailID           string `json:"failId,omitempty"`
}

type replyBoxResult struct {
	Errors   []string `json:"errors"`
	ReplyBox struct {
		After        replyBoxShown  `json:"after"`
		Calls        []string       `json:"calls"`
		Retried      *replyBoxShown `json:"retried"`
		RetriedCalls []string       `json:"retriedCalls"`
	} `json:"replyBox"`
}

func TestAReplyFromTheMessageBoxSettlesTheOpenQuestionItAnswers(t *testing.T) {
	t.Parallel()
	all := []string{"first question", "second question", "third question"}
	without := []string{"first question", "third question"}
	for _, tc := range []struct {
		name  string
		spec  replyBoxSpec
		cards []string
		calls []string
	}{
		{"an open question", replyBoxSpec{ReplyTo: "second question"}, without, []string{"/api/send", "/api/ack"}},
		{"a message that asks nothing", replyBoxSpec{ReplyTo: "just news"}, all, []string{"/api/send"}},
		{"a question edited before the send is answered", replyBoxSpec{ReplyTo: "second question", EditBeforeAnswer: true},
			[]string{"first question", "second question, edited", "third question"}, []string{"/api/send"}},
		{"a question the card's button is at work on", replyBoxSpec{ReplyTo: "second question", Answering: true}, all, []string{"/api/send"}},
		{"a handled report that fails", replyBoxSpec{ReplyTo: "second question", FailID: "second question"}, without, []string{"/api/send", "/api/ack"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, alice := needsEnv(t)
			if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "just news"}); err != nil {
				t.Fatal(err)
			}
			var asked string
			for _, q := range e.questions(t) {
				if q.Text == "second question" {
					asked = q.ID
				}
			}
			spec := tc.spec
			if spec.FailID != "" {
				spec.FailID = asked
			}
			var got replyBoxResult
			out := runHarness(t, e, spec, func() {
				if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Replaces: asked, Text: "second question, edited"}); err != nil {
					t.Error(err)
				}
			})
			if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Errors) > 0 {
				t.Fatalf("harness: %v %s", err, out)
			}
			r := got.ReplyBox
			cards := slices.Clone(r.After.Cards)
			// A question whose report failed is read, so it has left the list.
			slices.Sort(cards)
			if !slices.Equal(cards, tc.cards) || !slices.Equal(r.Calls, tc.calls) {
				t.Fatalf("cards %q, calls %q; want %q, %q", cards, r.Calls, tc.cards, tc.calls)
			}
			if r.After.Draft != "" || r.After.Resend != "" {
				t.Errorf("the sent text is offered again: %+v", r.After)
			}
			if tc.spec.FailID == "" {
				if len(r.After.Retries) != 0 || strings.Contains(r.After.Outcome, "Could not") {
					t.Errorf("after %+v", r.After)
				}
				return
			}
			if !strings.HasPrefix(r.After.Outcome, "Reply sent. Could not mark the question handled. ") || len(r.After.Retries) != 1 {
				t.Fatalf("a failed report: %+v", r.After)
			}
			// The harness fails the report once: the retry reports it and sends nothing.
			if r.Retried == nil || len(r.Retried.Retries) != 0 || !slices.Equal(r.RetriedCalls, []string{"/api/ack"}) {
				t.Fatalf("retry: %+v, calls %q", r.Retried, r.RetriedCalls)
			}
		})
	}
}
