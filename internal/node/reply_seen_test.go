package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestAReplyMarksTheParentItAnswersSeenAtTheVersionShown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unread := func(e *surfEnv, agent string) (n int) { return len(e.inbox(agent)) }

	t.Run("shown in the inbox", func(t *testing.T) {
		e := newSurf(t)
		alice, bob := e.agent("alice"), e.agent("bob")
		q := e.send(SendInput{Agent: alice, Text: "ready?", To: []string{bob}})
		other := e.send(SendInput{Agent: alice, Text: "and this", To: []string{bob}})
		e.inbox(bob)
		e.send(SendInput{Agent: bob, Text: "yes", ReplyTo: q.ID, Thread: true})
		if es := e.inbox(bob); len(es) != 1 || es[0].ID != other.ID {
			t.Fatalf("after the reply: %+v", es)
		}
		res, err := e.s.Seen(ctx, bob, []store.Read{{Key: q.ID}, {Key: other.ID}})
		if err != nil || res[0].Reason != SeenAlready || !res[1].Confirmed {
			t.Fatalf("the page after the reply: %+v %v", res, err)
		}
		if n := unread(e, bob); n != 0 {
			t.Fatalf("%d unread", n)
		}
		e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "ready now?"})
		if es := e.inbox(bob); len(es) != 1 || es[0].Kind != EntryReplaced {
			t.Fatalf("a later edit is news: %+v", es)
		}
		e.send(SendInput{Agent: bob, Text: "still yes", ReplyTo: q.ID})
		if n := unread(e, bob); n != 0 {
			t.Fatalf("%d unread after answering the edit", n)
		}
	})
	t.Run("shown in its thread", func(t *testing.T) {
		e := newSurf(t)
		alice, bob := e.agent("alice"), e.agent("bob")
		q := e.send(SendInput{Agent: alice, Text: "ready?", To: []string{bob}})
		if _, err := e.s.Thread(ctx, bob, q.ID, ""); err != nil {
			t.Fatal(err)
		}
		e.send(SendInput{Agent: bob, Text: "yes", ReplyTo: q.ID})
		if n := unread(e, bob); n != 0 {
			t.Fatalf("%d unread", n)
		}
	})
	t.Run("never shown", func(t *testing.T) {
		e := newSurf(t)
		alice, bob := e.agent("alice"), e.agent("bob")
		q := e.send(SendInput{Agent: alice, Text: "ready?", To: []string{bob}})
		e.send(SendInput{Agent: bob, Text: "yes", ReplyTo: q.ID})
		if n := unread(e, bob); n != 1 {
			t.Fatalf("%d unread, want the message bob was not shown", n)
		}
	})
	t.Run("edited since", func(t *testing.T) {
		e := newSurf(t)
		alice, bob := e.agent("alice"), e.agent("bob")
		if _, err := e.s.Levels(ctx, bob, "", store.LevelAll); err != nil {
			t.Fatal(err)
		}
		q := e.send(SendInput{Agent: alice, Text: "for all"})
		if n := unread(e, bob); n != 1 {
			t.Fatalf("%d unread", n)
		}
		e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "for all, edited"})
		e.send(SendInput{Agent: bob, Text: "noted", ReplyTo: q.ID})
		if es := e.inbox(bob); len(es) != 1 || es[0].Text != "for all, edited" {
			t.Fatalf("the new text was never shown: %+v", es)
		}
	})
	t.Run("a refused reply", func(t *testing.T) {
		e := newSurf(t)
		alice, bob := e.agent("alice"), e.agent("bob")
		q := e.send(SendInput{Agent: alice, Text: "ready?", To: []string{bob}})
		page := e.inbox(bob)
		if _, err := e.s.Send(ctx, SendInput{Agent: bob, Text: "yes", ReplyTo: q.ID, ReplyVersion: "0123456789ab"}); err == nil {
			t.Fatal("a reply to another version was sent")
		}
		if n := unread(e, bob); n != 1 {
			t.Fatalf("%d unread", n)
		}
		e.confirmPage(bob, page)
	})
}
