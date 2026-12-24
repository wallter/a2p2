package node

import (
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

// A wait goes on when its harness is killed, and prints into a file that nobody
// reads. Only a later wait of the same session shows that the print was read.
func TestMailPrintedInOneSessionStaysUnreadInAnother(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	id := e.send(SendInput{Agent: alice, Text: "one", To: []string{bob}}).ID
	wait := func(session string) int {
		t.Helper()
		v := e.wait(bob, WaitOpts{Confirm: true, Session: session})
		if v.Unread == 0 {
			return 0
		}
		if err := e.s.Reported(t.Context(), bob, session, []store.Read{{Key: v.Entries[0].Key, Version: v.Entries[0].Version}}, false); err != nil {
			t.Fatal(err)
		}
		return v.Unread
	}
	hook := func(session string) int {
		t.Helper()
		u, err := e.s.HookUnread(t.Context(), bob, session, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return u.Count
	}
	wakes := func(session string) int {
		return e.wait(bob, WaitOpts{Hook: true, Signal: true, Session: session, InboxOpts: InboxOpts{Listen: ListenOpts{Kind: ListenHook}}}).Unread
	}
	if wait("claude:dead") != 1 || hook("claude:dead") != 0 || wakes("claude:dead") != 0 {
		t.Fatal("the session that got the print is told again")
	}
	if hook("claude:new") != 1 || wakes("claude:new") != 1 {
		t.Fatal("the hooks of a new session are silent about mail it never got")
	}
	if hook("") != 0 {
		t.Fatal("a session that is not known counts as the same")
	}
	if n := wait("claude:new"); n != 1 {
		t.Fatalf("the new session got %d", n)
	}
	// Two open sessions with one name end this: each confirms its own print.
	if n := wait("claude:dead"); n != 0 {
		t.Fatalf("printed twice in a session: %d", n)
	}
	if es := e.look(bob, InboxOpts{}).Entries; len(es) != 0 {
		t.Fatalf("still unread: %+v, want none (%s)", es, id)
	}
}

func TestAWaitThatEndsWithoutMailCountsWhatDidNotWakeIt(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	if v := e.wait(bob, WaitOpts{}); v.NoWake != 0 {
		t.Fatalf("%+v", v)
	}
	e.send(SendInput{Agent: alice, Text: "@everyone stop all deploys"})
	e.send(SendInput{Agent: alice, Text: "FYI done", To: []string{bob}})
	if v := e.wait(bob, WaitOpts{}); v.Unread != 0 || v.NoWake != 2 {
		t.Fatalf("%+v", v)
	}
}
