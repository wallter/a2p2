package node

import (
	"context"
	"testing"
)

func TestReadOnlyViewsNeverMarkSeen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	alice, err := e.s.Register(ctx, "test", "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := e.s.Register(ctx, "test", "bob", "")
	if err != nil {
		t.Fatal(err)
	}
	sent, err := e.s.Send(ctx, SendInput{
		Agent: alice.ID,
		Room:  "local",
		Text:  "need answer",
		To:    []string{bob.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	assertStillUnread := func(where string) {
		t.Helper()
		un, err := e.s.Unread(ctx, bob.ID, "", true)
		if err != nil {
			t.Fatalf("%s: Unread: %v", where, err)
		}
		if un.Count == 0 {
			t.Fatalf("[ARCH: readonly-no-seen] %s marked bob's unread message as seen (Unread.Count == 0). Why: inbox listing, history, thread, and summary views must never create reading receipts without Seen (AGENTS.md). Fix: use read-only queries without calling Seen.", where)
		}
	}

	if _, err := e.s.Inbox(ctx, bob.ID, "", InboxOpts{}); err != nil {
		t.Fatalf("Inbox: %v", err)
	}
	assertStillUnread("Inbox")

	if _, err := e.s.History(ctx, bob.ID, "local", "", 50); err != nil {
		t.Fatalf("History: %v", err)
	}
	assertStillUnread("History")

	if _, err := e.s.Thread(ctx, bob.ID, sent.ID, ""); err != nil {
		t.Fatalf("Thread: %v", err)
	}
	assertStillUnread("Thread")

	if _, err := e.s.Status(ctx); err != nil {
		t.Fatalf("Status: %v", err)
	}
	assertStillUnread("Status")
}
