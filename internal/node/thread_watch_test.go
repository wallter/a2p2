package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// manySiblings is more replies beside a watched branch than an ordinary
// thread holds, so a look that stopped early would miss the branch.
const manySiblings = 70

// deepChain is a chain of replies too deep to climb parent by parent.
const deepChain = 260

// watchedBranch starts a thread of bob's with one reply of alice's, the
// message whose branch the tests watch.
func (e *surfEnv) watchedBranch(alice, bob string) (root, top Sent) {
	e.t.Helper()
	root = e.send(SendInput{Agent: bob, Text: "start"})
	return root, e.send(SendInput{Agent: alice, Text: "top", ReplyTo: root.ID, To: []string{bob}})
}

func (e *surfEnv) replies(n int, in SendInput) (last Sent) {
	e.t.Helper()
	for range n {
		last = e.send(in)
	}
	return last
}

func (e *surfEnv) chain(n int, in SendInput) (last Sent) {
	e.t.Helper()
	for range n {
		last = e.send(in)
		in.ReplyTo = last.ID
	}
	return last
}

func wantThreadNew(t *testing.T, a *armedInbox, last string) {
	t.Helper()
	select {
	case r := <-a.ch:
		if r.err != nil || !r.v.ThreadNew {
			t.Fatalf("the wait ended without the reply: %+v %v", r.v, r.err)
		}
		if es := r.v.ThreadEntries; len(es) == 0 || es[len(es)-1].ID != last {
			t.Fatalf("the view does not end with %s: %+v", last, es)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the reply did not end the wait")
	}
}

func TestABranchWatchFindsAReplyBehindManySiblings(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root, top := e.watchedBranch(alice, bob)
	a, _ := e.armOpts(bob, InboxOpts{Thread: top.ID, ThreadAfter: top.ID})
	e.replies(manySiblings, SendInput{Agent: alice, Text: "sibling", ReplyTo: root.ID, To: []string{carol}})
	a.still(t)
	reply := e.send(SendInput{Agent: alice, Text: "reply", ReplyTo: top.ID, To: []string{carol}})
	wantThreadNew(t, a, reply.ID)
}

func TestAFreshBranchWatchAfterManySiblingsReportsNothingNew(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root, top := e.watchedBranch(alice, bob)
	e.replies(manySiblings, SendInput{Agent: alice, Text: "sibling", ReplyTo: root.ID, To: []string{carol}})
	if v := e.look(bob, InboxOpts{Thread: top.ID}); v.ThreadNew || v.ThreadHead != top.ID {
		t.Fatalf("new %v, head %s, want the branch's only message %s", v.ThreadNew, v.ThreadHead, top.ID)
	}
}

func TestABranchWatchFollowsADeepChain(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	_, top := e.watchedBranch(alice, bob)
	last := e.chain(deepChain, SendInput{Agent: alice, Text: "deeper", ReplyTo: top.ID, To: []string{carol}})
	if v := e.look(bob, InboxOpts{Thread: top.ID}); v.ThreadNew || v.ThreadHead != last.ID {
		t.Fatalf("new %v, head %s, want the end of the chain %s", v.ThreadNew, v.ThreadHead, last.ID)
	}
	a, _ := e.armOpts(bob, InboxOpts{Thread: top.ID, ThreadAfter: last.ID})
	a.still(t)
	reply := e.send(SendInput{Agent: alice, Text: "reply", ReplyTo: last.ID, To: []string{carol}})
	wantThreadNew(t, a, reply.ID)
}

func TestUnreadMailDeepInAWatchedBranchIsNotOtherMail(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	root, top := e.watchedBranch(alice, bob)
	e.chain(deepChain, SendInput{Agent: alice, Text: "deeper", ReplyTo: top.ID, To: []string{bob}})
	sibling := e.send(SendInput{Agent: alice, Text: "sibling", ReplyTo: root.ID, To: []string{bob}})
	onlyEntry(t, e.look(bob, InboxOpts{Thread: top.ID}).Entries, sibling.ID)
}

func TestABranchWatchTakesAnAnchorOutsideTheBranch(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
	root, top := e.watchedBranch(alice, bob)
	sibling := e.send(SendInput{Agent: alice, Text: "sibling", ReplyTo: root.ID, To: []string{carol}})
	for _, o := range []InboxOpts{{Thread: top.ID, After: sibling.ID}, {Thread: top.ID, ThreadAfter: sibling.ID}} {
		if v := e.look(bob, o); v.ThreadNew || v.ThreadHead != sibling.ID {
			t.Fatalf("nothing follows the anchor: %+v", v)
		}
	}
	e.send(SendInput{Agent: alice, Text: "reply", ReplyTo: top.ID, To: []string{carol}})
	if v := e.look(bob, InboxOpts{Thread: top.ID, After: sibling.ID}); !v.ThreadNew {
		t.Fatalf("the reply follows the anchor: %+v", v)
	}
}

// arrives makes a reply of alice's to parent that this machine did not write
// itself, and returns a function that stores it with or without its text.
func (e *surfEnv) arrives(root, parent string, created time.Time, to ...core.Addressee) (id string, put func(text bool)) {
	e.t.Helper()
	rec, err := core.NewRecord(e.key, core.RecordFields{Room: e.s.LocalRoom(), Epoch: "00000000000000e1", Seq: 1,
		Kind: core.KindMessage, Agent: "alice", Thread: root, Parent: parent, Created: created, Text: "late", To: to})
	if err != nil {
		e.t.Fatal(err)
	}
	return rec.ID(), func(text bool) {
		e.t.Helper()
		r := rec
		if !text {
			r = rec.WithoutBody()
		}
		v, err := r.Verified(testKeys)
		if err != nil {
			e.t.Fatal(err)
		}
		if _, err := e.st.PutRecord(context.Background(), v, store.PutOpts{Now: time.Now(), MayRead: true}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func TestAReplyWhoseTextComesAfterTheWatchBeganIsNew(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	root, top := e.watchedBranch(alice, bob)
	id, put := e.arrives(root.ID, top.ID, time.Now().Add(time.Second))
	put(false)
	first := e.look(bob, InboxOpts{Thread: top.ID})
	if first.ThreadNew || first.ThreadHead != top.ID {
		t.Fatalf("a reply without its text is the baseline: %+v", first)
	}
	put(true)
	v := e.look(bob, InboxOpts{Thread: top.ID, ThreadAfter: first.ThreadHead})
	if !v.ThreadNew || v.ThreadEntries[len(v.ThreadEntries)-1].ID != id {
		t.Fatalf("the reply can be read now: %+v", v)
	}
}

func TestAnUnreadReplyOfTheWatchedBranchHidesNoOtherMail(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	root, top := e.watchedBranch(alice, bob)
	_, put := e.arrives(root.ID, top.ID, time.Now().Add(time.Minute), core.Addressee{Node: e.s.m.ID, Agent: "bob"})
	put(true)
	first := e.look(bob, InboxOpts{Thread: top.ID})
	if first.OtherNew || first.OtherHead != ThreadNone {
		t.Fatalf("mail of the branch counts as other mail: %+v", first)
	}
	m := e.send(SendInput{Agent: alice, Text: "something else", To: []string{bob}})
	v := e.look(bob, InboxOpts{Thread: top.ID, ThreadAfter: first.ThreadHead, OtherAfter: first.OtherHead})
	if !v.OtherNew {
		t.Fatalf("other mail %s did not end the wait: %+v", m.ID, v)
	}
}

// BenchmarkThreadWatchLook measures the thread part of one wake-up of an
// idle watch: a thread of 2,000 messages with nothing new after the start.
func BenchmarkThreadWatchLook(b *testing.B) {
	const messages = 2000
	for _, bc := range []struct {
		name          string
		branch, chain bool // watch the branch; the messages are a chain in it
		own           bool // bob wrote them, after the start
		siblings      int  // replies beside the branch, after the start
	}{
		{name: "thread"},
		{name: "small branch", branch: true},
		{name: "branch of all", branch: true, chain: true},
		{name: "branch of all, siblings after the start", branch: true, chain: true, siblings: manySiblings},
		{name: "thread, own replies after the start", own: true},
	} {
		b.Run(bc.name, func(b *testing.B) {
			e := newSurf(b)
			alice, bob, carol := e.agent("alice"), e.agent("bob"), e.agent("carol")
			root, top := e.watchedBranch(alice, bob)
			o := InboxOpts{Thread: root.ID}
			if bc.branch {
				o.Thread = top.ID
			}
			sibling := SendInput{Agent: alice, Text: "filler", ReplyTo: root.ID, To: []string{carol}}
			in := sibling
			if bc.own {
				in.Agent = bob
			}
			if bc.chain {
				in.ReplyTo = top.ID
				o.ThreadAfter = e.chain(messages, in).ID
			} else {
				o.ThreadAfter = e.replies(messages, in).ID
			}
			if bc.own {
				o.ThreadAfter = top.ID
			}
			e.replies(bc.siblings, sibling)
			label, err := e.s.label(bob)
			if err != nil {
				b.Fatal(err)
			}
			ctx := context.Background()
			w, err := e.s.watchThread(ctx, bob, label, o, inboxFilter{})
			if err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if found, err := e.s.moved(ctx, w, label); err != nil || found {
					b.Fatal(found, err)
				}
			}
		})
	}
}
