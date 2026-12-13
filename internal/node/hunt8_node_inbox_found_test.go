package node

// A hunt test: Trace tells whether the daemon holds an addressee's Seen for
// a message ("whether the daemon has the agent's Seen (or its handled
// report) for the message", RecipientView.Read). A message whose text
// expired before its addressee read it reaches that agent as an expired
// notice, whose key is "x:"+id, and Seen confirms that key: the reads row it
// writes names the message (Msg is its id). The reading rule counts that
// confirmation as the agent's Seen for the message everywhere else (unconfirmed
// and decide walk the keys id and "x:"+id alike), but Trace looks up only id
// (surface_trace.go, the single-key loop): an addressee who read an expired
// message and confirmed its notice traces as "not read yet", and the a2p2
// trace text says so.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestTraceSaysReadForAnExpiredNoticeConfirmed(t *testing.T) {
	e := newSurf(t)
	ctx := context.Background()
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice, bob := e.agent("alice"), e.agent("bob")

	// The control: a message confirmed from its inbox reads as read.
	live := e.send(SendInput{Agent: alice, Text: "live", To: []string{bob}})
	if es := e.read(bob); len(es) != 1 || es[0].ID != live.ID || es[0].Key != live.ID {
		t.Fatalf("bob's inbox = %+v, want %s", es, live.ID)
	}
	tr, err := e.s.Trace(ctx, live.ID)
	if err != nil || len(tr.To) != 1 || tr.To[0].Agent != bob || !tr.To[0].Read {
		t.Fatalf("control trace = %+v, %v", tr, err)
	}

	// A message whose text expires before bob reads it: his inbox shows its
	// expired notice, and Seen confirms it under the key "x:"+id.
	old := e.send(SendInput{Agent: alice, Text: "old", To: []string{bob}})
	at = at.Add(store.Retention + time.Minute)
	es := e.read(bob)
	if len(es) != 1 || es[0].Kind != EntryExpired || es[0].Key != "x:"+old.ID {
		t.Fatalf("bob's inbox = %+v, want the expired notice of %s", es, old.ID)
	}
	tr, err = e.s.Trace(ctx, old.ID)
	if err != nil || len(tr.To) != 1 || tr.To[0].Agent != bob {
		t.Fatalf("trace = %+v, %v", tr, err)
	}
	// The daemon holds bob's Seen for the message: his confirmation names it
	// (the reads row's msg is old.ID). Trace must say read.
	if !tr.To[0].Read {
		t.Fatalf("trace says %s has not read %s, though Seen confirmed its expired notice %q", bob, old.ID, "x:"+old.ID)
	}
}

// A question whose author replaces its text keeps its choices: a replace
// carries none and changes only the text (surface_send.go), so every view
// -- inbox, thread, history -- shows the original's choices with the new
// text (found by the eighth hunt through the page).
func TestAReplacedQuestionKeepsItsChoices(t *testing.T) {
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	q := e.send(SendInput{Agent: alice, Text: "Ship it?", To: []string{bob}, Choices: []string{"Yes", "No"}})
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "Ship it today?"})
	choicesOf := func(what string, es []Entry) {
		t.Helper()
		for _, x := range es {
			if x.ID == q.ID && x.Kind == EntryMessage {
				if x.Text != "Ship it today?" || !slices.Equal(x.Choices, []string{"Yes", "No"}) {
					t.Fatalf("%s: text %q choices %v", what, x.Text, x.Choices)
				}
				return
			}
		}
		t.Fatalf("%s: no entry for the question in %+v", what, es)
	}
	th, err := e.s.Thread(ctx, bob, q.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	choicesOf("thread", th)
	hist, err := e.s.History(ctx, "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	choicesOf("history", hist)
	choicesOf("inbox", e.read(bob))
}
