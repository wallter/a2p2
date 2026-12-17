package node

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestAQuestionAlertEscapesTheAskersText(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	e.send(SendInput{Agent: alice, Text: "Ship it?\x1b[2K\u202e ❤\ufe0f\nnow", To: []string{e.s.HumanID()}})
	as, err := e.s.Alerts(ctx, 0)
	if err != nil || len(as) != 1 || as[0].Text != alice+` [this machine] asks: Ship it?\u{1b}[2K\u{202e} ❤`+"\ufe0f\nnow" {
		t.Fatalf("alerts: %+v %v", as, err)
	}
}

// E2: a room label and the names in the text a person approves are
// isolated, so right-to-left text in them cannot reorder the words and
// punctuation around them; the same in a send with files.
func TestARightToLeftLabelIsIsolatedInTheTextAPersonApproves(t *testing.T) {
	label := "שלום (prod)"
	got := requestText(store.Request{Kind: "add", Action: ActionAdmit, Room: "r_1", Node: "0123", Name: "bob"}, label, nil)
	if want := "add machine 0123 (" + Isolate("bob") + ") to room " + Isolate(label) + " (r_1) as a member, without earlier history"; got != want {
		t.Fatalf("request text %q, want %q", got, want)
	}
	sv := &SendView{Agent: "alice@01234567", To: []string{"bob@89abcdef"}, Files: []SendFileView{{}}}
	if got := sendText(sv, label, "r_1", 3); !strings.Contains(got, Isolate("bob@89abcdef")+" in room "+Isolate(label)+" (r_1)") ||
		!strings.Contains(got, "by agent "+Isolate("alice@01234567")) {
		t.Fatalf("send text %q", got)
	}
}
