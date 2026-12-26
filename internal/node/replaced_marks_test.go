package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func editedOf(t *testing.T, what string, es []Entry, id string) bool {
	t.Helper()
	for _, e := range es {
		if e.ID == id && e.Kind == EntryMessage {
			return e.Edited
		}
	}
	t.Fatalf("%s: no message entry for %s in %+v", what, id, es)
	return false
}

func TestThreadBranchAndHistoryMarkAMessageReplacedAfterItsReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	q := e.send(SendInput{Agent: alice, Text: "May I run the read-only tests?", To: []string{bob}, Choices: []string{"Yes", "No"}})
	e.read(bob)
	yes := e.send(SendInput{Agent: bob, Text: "Yes", ReplyTo: q.ID})
	e.send(SendInput{Agent: alice, Replaces: q.ID, Text: "May I force-push main?"})

	th, err := e.s.Thread(ctx, bob, q.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if !editedOf(t, "thread", th, q.ID) || editedOf(t, "thread", th, yes.ID) {
		t.Fatalf("thread: question edited %v, answer edited %v; want true, false",
			editedOf(t, "thread", th, q.ID), editedOf(t, "thread", th, yes.ID))
	}
	br, err := e.s.m.Branch(ctx, e.s.local, q.ID)
	if err != nil || !editedOf(t, "branch", br, q.ID) {
		t.Fatalf("branch %+v %v: question not marked edited", br, err)
	}
	hist, err := e.s.History(ctx, "", "", "", 0)
	if err != nil || !editedOf(t, "history", hist, q.ID) || editedOf(t, "history", hist, yes.ID) {
		t.Fatalf("history %+v %v: question not marked edited", hist, err)
	}
}

func TestAReplaceReturnsTheIdTheMessageKeepsReadersSee(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice := e.agent("alice")
	m := e.send(SendInput{Agent: alice, Text: "v1"})
	if m.Message != m.ID || m.ID == "" {
		t.Fatalf("a new message is its own record: %+v", m)
	}
	s := e.send(SendInput{Agent: alice, Text: "v2", Replaces: m.ID})
	if s.Message != m.ID || s.ID == m.ID {
		t.Fatalf("replace: kept %s, record %s, want kept %s", s.Message, s.ID, m.ID)
	}

	hist, err := e.s.History(ctx, "", "", "", 0)
	if err != nil || len(hist) != 1 || hist[0].ID != m.ID || hist[0].Record == s.ID {
		t.Fatalf("history: %+v %v", hist, err)
	}

	r := e.send(SendInput{Agent: alice, Text: "reply", ReplyTo: m.ID})
	th, err := e.s.Thread(ctx, alice, m.ID, "")
	if err != nil || len(th) != 2 || th[1].ID != r.ID || th[1].Parent != m.ID {
		t.Fatalf("reply to the message id: thread %+v %v", th, err)
	}

	if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "no", ReplyTo: s.ID}); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("reply to the record id: %v", err)
	}

	s2 := e.send(SendInput{Agent: alice, Text: "v3", Replaces: m.ID})
	if s2.Message != m.ID {
		t.Fatalf("a further replace: kept %s, want %s", s2.Message, m.ID)
	}

	if _, err := e.s.Send(ctx, SendInput{Agent: alice, Text: "no", Replaces: s.ID}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("replace of the record id: %v", err)
	}
}

func TestAMessageNeverReplacedIsNotMarkedEditedAndOneShownFreshAfterAReplacementIs(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	plain := r.send("alice", Draft{To: r.to("bob"), Text: "plain"})
	changed := r.send("alice", Draft{To: r.to("bob"), Text: "v0"})
	r.tick()
	if _, err := r.m.Replace(context.Background(), mRoom, "alice", changed, "v1"); err != nil {
		t.Fatal(err)
	}
	es := r.inbox("bob")
	if editedOf(t, "inbox", es, plain) || !editedOf(t, "inbox", es, changed) {
		t.Fatalf("inbox %+v: want only %s edited", es, changed)
	}
	th, err := r.m.Thread(context.Background(), mRoom, plain)
	if err != nil || editedOf(t, "thread", th, plain) {
		t.Fatalf("thread of a plain message %+v %v", th, err)
	}
}

func viewEntry(t *testing.T, what string, es []Entry, id string) Entry {
	t.Helper()
	for _, e := range es {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("%s: no entry for %s in %+v", what, id, es)
	return Entry{}
}

func TestAnExpiredReplacementKeepsTheMessageMarkedEditedAndNeverShowsItsFirstText(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob", "carol"), Text: "deploy A"})
	r.putBackdated(q, "00000000000000d2", 1, "deploy B", 5*time.Minute)
	if e := viewEntry(t, "bob's inbox", r.inbox("bob"), q); e.Text != "deploy B" || !e.Edited {
		t.Fatalf("bob's inbox before the expiry: %+v", e)
	}
	r.now = r.now.Add(10 * time.Minute)
	if err := r.m.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	th, err := r.m.Thread(ctx, mRoom, q)
	if err != nil {
		t.Fatal(err)
	}
	br, err := r.m.Branch(ctx, mRoom, q)
	if err != nil {
		t.Fatal(err)
	}
	for what, es := range map[string][]Entry{"thread": th, "branch": br, "carol's inbox": r.inbox("carol")} {
		e := viewEntry(t, what, es, q)
		if e.Kind != EntryExpired || !e.Edited || e.Text != "" || e.Version != "" {
			t.Fatalf("%s after the replacement expired: %+v, want an expired entry marked edited", what, e)
		}
	}

	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); err != nil {
		t.Fatalf("handled by the reader shown the replacement: %v", err)
	}
}

func TestALiveReplacementAfterAnExpiredOneIsShownAndAnExpiredMessageNeverReplacedIsNotMarked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "deploy A"})
	r.putBackdated(q, "00000000000000d2", 1, "deploy B", 5*time.Minute)
	r.now = r.now.Add(10 * time.Minute)
	if err := r.m.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "deploy C"); err != nil {
		t.Fatal(err)
	}
	th, err := r.m.Thread(ctx, mRoom, q)
	if err != nil {
		t.Fatal(err)
	}
	if e := viewEntry(t, "thread", th, q); e.Kind != EntryMessage || e.Text != "deploy C" || !e.Edited {
		t.Fatalf("thread with a newer live replacement: %+v", e)
	}
	if e := viewEntry(t, "inbox", r.inbox("bob"), q); e.Kind != EntryMessage || e.Text != "deploy C" || !e.Edited {
		t.Fatalf("inbox with a newer live replacement: %+v", e)
	}

	plain := r.send("alice", Draft{To: r.to("carol"), Text: "plain"})
	r.now = r.now.Add(store.Retention + time.Hour)
	if err := r.m.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if e := viewEntry(t, "carol's inbox", r.inbox("carol"), plain); e.Kind != EntryExpired || e.Edited {
		t.Fatalf("an expired message never replaced: %+v, want expired and not edited", e)
	}
}
