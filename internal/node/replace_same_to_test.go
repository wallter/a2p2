package node

import (
	"strings"
	"testing"
	"time"
)

func TestAReplacementMayNameTheSameAddresseesAgainAndNoOthers(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice := e.agent("alice")
	bob, carol := e.agent("bob"), e.agent("carol")
	sent, err := e.s.Send(t.Context(), SendInput{Agent: alice, Text: "first", To: []string{bob}})
	if err != nil {
		t.Fatal(err)
	}
	replace := func(text string, to ...string) error {
		_, err := e.s.Send(t.Context(), SendInput{Agent: alice, Text: text, Replaces: sent.ID, To: to})
		return err
	}
	if err := replace("second", "bob"); err != nil {
		t.Fatalf("the same addressee: %v", err)
	}
	for _, to := range [][]string{{carol}, {bob, carol}, {Everyone}, {All}} {
		if err := replace("third", to...); err == nil || !strings.Contains(err.Error(), "the same addressees or none") {
			t.Fatalf("%v: %v", to, err)
		}
	}
	post, err := e.s.Send(t.Context(), SendInput{Agent: alice, Text: "@everyone a post", To: []string{Everyone}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(t.Context(), SendInput{Agent: alice, Text: "@everyone edited", Replaces: post.ID, To: []string{Everyone}}); err != nil {
		t.Fatalf("everyone again: %v", err)
	}
}

func TestWhoamiSaysWhichOfItsQuestionsToSomebodyGotNoAnswer(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	now := time.Now()
	e.now = func() time.Time { return now }
	e.restart()
	alice, bob := e.agent("alice"), e.agent("bob")
	send := func(in SendInput) Sent {
		t.Helper()
		in.Agent = alice
		sent, err := e.s.Send(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	open := send(SendInput{Text: "can you look?", To: []string{bob}})
	answered := send(SendInput{Text: "and this?", To: []string{bob}})
	handled := send(SendInput{Text: "and that?", To: []string{bob}})
	send(SendInput{Text: "FYI done", To: []string{bob}})
	for range 120 {
		send(SendInput{Text: "a post to the room"})
	}
	if _, err := e.s.Inbox(t.Context(), bob, "", InboxOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Send(t.Context(), SendInput{Agent: bob, Text: "yes", ReplyTo: answered.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Ack(t.Context(), bob, handled.ID, ""); err != nil {
		t.Fatal(err)
	}
	line := func() string {
		t.Helper()
		who, err := e.s.Identity(t.Context(), alice)
		if err != nil {
			t.Fatal(err)
		}
		return who.Unanswered
	}
	if got := line(); got != "" {
		t.Fatalf("too young to ask after: %q", got)
	}
	now = now.Add(3 * time.Hour)
	got := line()
	if !strings.HasPrefix(got, "1 message you sent") || !strings.Contains(got, ShortID(open.ID)+" (to "+bob+", 3h") {
		t.Fatalf("%q", got)
	}
	// A closing reply is not another request. An explicit choice still is.
	parent, err := e.s.Send(t.Context(), SendInput{Agent: bob, Text: "report", To: []string{alice}})
	if err != nil {
		t.Fatal(err)
	}
	send(SendInput{Text: "Thanks", ReplyTo: parent.ID})
	choice := send(SendInput{Text: "Next step", ReplyTo: parent.ID, Choices: []string{"test", "ship"}})
	now = now.Add(2 * time.Hour)
	if got := line(); !strings.HasPrefix(got, "2 messages") || !strings.Contains(got, ShortID(choice.ID)) || !strings.Contains(got, ShortID(open.ID)) {
		t.Fatalf("expected thread starter and choice only: %q", got)
	}
	now = now.Add(unansweredFor)
	if got := line(); got != "" {
		t.Fatalf("too old: %q", got)
	}
}
