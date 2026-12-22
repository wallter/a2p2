package node

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestAnUnreadMessageSaysWhenItNamesTheReaderAlone(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	e.level(bob, "", store.LevelAll)
	e.send(SendInput{Agent: alice, Text: "alone", To: []string{bob}})
	e.send(SendInput{Agent: alice, Text: "one of two", To: []string{alice, bob}})
	e.send(SendInput{Agent: alice, Text: "to the room"})
	var only []string
	for _, x := range e.inbox(bob) {
		if x.OnlyYou {
			only = append(only, x.Text)
		}
	}
	if !slices.Equal(only, []string{"alone"}) {
		t.Fatalf("only for bob: %q", only)
	}
	es, err := e.s.History(context.Background(), "", "", "", 0)
	if err != nil || slices.ContainsFunc(es, func(x Entry) bool { return x.OnlyYou || x.ToYou }) {
		t.Fatalf("the history of the room has no reader: %+v %v", es, err)
	}
}

func TestAReplyToAllAddressesThoseTheThreadNamesWhoHaveNotPosted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	lead, w1, w2 := e.agent("lead"), e.agent("w1"), e.agent("w2")
	late, me := e.agent("late"), e.agent("me")
	kick := e.send(SendInput{Agent: lead, Text: "who takes it?", To: []string{w1, w2, me}})
	r := e.send(SendInput{Agent: w1, Text: "ask late", ReplyTo: kick.ID, To: []string{lead, late}})
	to := func(in SendInput) []string {
		t.Helper()
		in.Agent, in.ReplyTo, in.Thread = me, r.ID, true
		if in.Text == "" {
			in.Text = "mine"
		}
		ids := e.s.AgentIDs(ctx, e.send(in).To)
		slices.Sort(ids)
		return ids
	}
	if got := to(SendInput{}); !slices.Equal(got, []string{lead, w1}) {
		t.Fatalf("a reply goes to %v, want the writers", got)
	}
	if got, want := to(SendInput{To: []string{All}}), []string{late, lead, w1, w2}; !slices.Equal(got, want) {
		t.Fatalf("a reply to all goes to %v, want %v", got, want)
	}

	// With another recipient, or with its machine, all is an agent's label.
	named := e.agent(All)
	if got := to(SendInput{To: []string{All, w1}}); !slices.Equal(got, []string{named, w1}) {
		t.Fatalf("all and another: %v", got)
	}
	if got := to(SendInput{To: []string{named}}); !slices.Equal(got, []string{named}) {
		t.Fatalf("all with its machine: %v", got)
	}

	// One client_ref stands for one of the two replies.
	to(SendInput{Text: "keyed", ClientRef: "k", To: []string{All}})
	_, err := e.s.Send(ctx, SendInput{Agent: me, ReplyTo: r.ID, Thread: true, Text: "keyed", ClientRef: "k"})
	if !isUser(err) {
		t.Fatalf("the same key without all: %v", err)
	}
}

func TestASendTellsOfUnreadMailTheAgentHasNotBeenShown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	want := func(except string, count int, from string) {
		t.Helper()
		if got := e.s.NewMail(ctx, bob, except); got != (NewMail{count, from}) {
			t.Fatalf("%+v, want %d from %q", got, count, from)
		}
	}
	want("", 0, "")
	q := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}})
	want("", 1, alice)
	want(ShortID(q.ID), 0, "") // the message being answered
	e.inbox(bob)
	want("", 0, "") // shown, still to confirm
	e.send(SendInput{Agent: carol, Text: "two", To: []string{bob}})
	e.send(SendInput{Agent: carol, Text: "for others"})
	want("", 1, carol)
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "one, edited"})
	want("", 2, carol) // the edit is news again
	if e.s.NewMail(ctx, HumanLabel, "") != (NewMail{}) {
		t.Fatal("the person was told")
	}
	if n := len(e.inbox(bob)); n != 2 {
		t.Fatalf("%d unread after it: it marks nothing", n)
	}
}

func TestMailFromAnExcludedAuthorIsLeftOutAndStaysUnread(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	e.send(SendInput{Agent: alice, Text: "noise", To: []string{bob}})
	for _, name := range []string{"alice", alice} {
		if v := e.look(bob, InboxOpts{NotFrom: []string{name}, Mark: true}); v.Unread != 0 {
			t.Fatalf("not from %s: a wait reports %d", name, v.Unread)
		}
	}
	e.send(SendInput{Agent: carol, Text: "news", To: []string{bob}})
	if v := e.look(bob, InboxOpts{NotFrom: []string{alice}}); len(v.Entries) != 1 || v.Entries[0].Text != "news" {
		t.Fatalf("%+v", v.Entries)
	}
	if v := e.look(bob, InboxOpts{From: []string{"alice", "carol"}, NotFrom: []string{"alice"}}); len(v.Entries) != 1 {
		t.Fatalf("with from: %+v", v.Entries)
	}
	if n := len(e.inbox(bob)); n != 2 {
		t.Fatalf("%d unread, want both", n)
	}
	if _, err := e.s.Inbox(context.Background(), bob, "", InboxOpts{NotFrom: []string{"alice@00000000"}}); !isUser(err) {
		t.Fatalf("an unknown machine: %v", err)
	}
	a := reportedKey("bob", "", inboxFilter{notFrom: []fromSel{{label: "x"}}})
	b := reportedKey("bob", "", inboxFilter{notFirst: []string{"x@"}})
	if a == b {
		t.Fatalf("two different waits share the key %s", a)
	}
}

func TestAReplyToAllKeepsTheNewestNamedWhenTheLimitCutsThem(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	lead, me := e.agent("lead"), e.agent("me")
	early, later := e.agent("early"), e.agent("later")
	kick := e.send(SendInput{Agent: lead, Text: "kickoff", To: []string{early}})
	for i := range core.MaxTo - 2 {
		e.send(SendInput{Agent: e.agent(fmt.Sprintf("w%02d", i)), Text: "finding", ReplyTo: kick.ID})
	}
	last := e.send(SendInput{Agent: lead, Text: "and you", ReplyTo: kick.ID, To: []string{later}})
	r := e.send(SendInput{Agent: me, Text: "all", ReplyTo: last.ID, Thread: true, To: []string{All}})
	got := e.s.AgentIDs(context.Background(), r.To)
	if len(got) != core.MaxTo || r.ToOmitted != 1 || !slices.Contains(got, later) || slices.Contains(got, early) {
		t.Fatalf("%d addressed, %d left out: %v", len(got), r.ToOmitted, got)
	}
}
