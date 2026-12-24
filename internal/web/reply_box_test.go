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
	Notes   string   `json:"notes"`
}

type replyBoxSpec struct {
	ReplyTo          string `json:"replyTo"`
	EditBeforeAnswer bool   `json:"editBeforeAnswer,omitempty"`
}

type replyBoxResult struct {
	Errors   []string `json:"errors"`
	ReplyBox struct {
		After replyBoxShown `json:"after"`
		Calls []string      `json:"calls"`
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
		{"an open question", replyBoxSpec{ReplyTo: "second question"}, without, []string{"/api/send"}},
		{"a message that asks nothing", replyBoxSpec{ReplyTo: "just news"}, all, []string{"/api/send"}},
		{"a question edited before the send is answered", replyBoxSpec{ReplyTo: "second question", EditBeforeAnswer: true},
			[]string{"first question", "second question, edited", "third question"}, []string{"/api/send"}},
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
			if _, err := e.s.Send(e.ctx, node.SendInput{Agent: e.agent(t, "bob"), ReplyTo: asked, Text: "I looked too"}); err != nil {
				t.Fatal(err)
			}
			var got replyBoxResult
			out := runHarness(t, e, tc.spec, func() {
				if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Replaces: asked, Text: "second question, edited"}); err != nil {
					t.Error(err)
				}
			})
			if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Errors) > 0 {
				t.Fatalf("harness: %v %s", err, out)
			}
			r := got.ReplyBox
			cards := slices.Clone(r.After.Cards)
			slices.Sort(cards)
			if !slices.Equal(cards, tc.cards) || !slices.Equal(r.Calls, tc.calls) {
				t.Fatalf("cards %q, calls %q; want %q, %q", cards, r.Calls, tc.cards, tc.calls)
			}
			if r.After.Draft != "" || r.After.Resend != "" {
				t.Errorf("the sent text is offered again: %+v", r.After)
			}
			if len(r.After.Retries) != 0 || strings.Contains(r.After.Outcome, "Could not") {
				t.Errorf("after %+v", r.After)
			}
			if tc.spec.ReplyTo == "second question" && !strings.Contains(r.After.Notes, "Not told: bob@") {
				t.Errorf("the notes of the send are not under the box: %q", r.After.Notes)
			}
		})
	}
}
