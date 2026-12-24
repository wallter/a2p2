package store

import (
	"context"
	"testing"
	"time"
)

func wantSession(t *testing.T, s *Store, session, label string, named bool) {
	t.Helper()
	l, n, err := s.SessionName(context.Background(), session, t0)
	if err != nil || l != label || n != named {
		t.Fatalf("%s: %q %v %v, want %q %v", session, l, n, err, label, named)
	}
}

func TestASessionKeepsItsChosenNameAndADerivedOneNeverReplacesIt(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	name := func(session, label string, named bool) {
		t.Helper()
		var err error
		if named {
			err = s.NameSession(ctx, session, label, t0)
		} else {
			err = s.OfferSessionName(ctx, session, label, false, t0)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	wantSession(t, s, "claude:1", "", false)
	before := s.InboxChanges()
	name("claude:1", "folder", false)
	wantSession(t, s, "claude:1", "folder", false)
	name("claude:1", "alice", true)
	name("claude:1", "folder", false)
	wantSession(t, s, "claude:1", "alice", true)
	name("claude:1", "bob", true)
	name("codex:1", "carol", true)
	if s.InboxChanges() != before {
		t.Fatal("naming a session woke the inbox")
	}
	s.Close()
	s = reopen(t, s)
	wantSession(t, s, "claude:1", "bob", true)
	wantSession(t, s, "codex:1", "carol", true)
	if s.NameSession(ctx, "", "x", t0) == nil || s.NameSession(ctx, "claude:2", "", t0) == nil {
		t.Fatal("an empty session or label was stored")
	}
}

func TestTheNameOfASessionUnusedFor30DaysIsSweptAndAUsedOneKept(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := context.Background()
	for _, session := range []string{"claude:old", "claude:used"} {
		if err := s.NameSession(ctx, session, "alice", t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.NameSession(ctx, "claude:used", "alice", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sweep := func(at time.Time) {
		t.Helper()
		if _, err := s.ExpireText(ctx, at, nil); err != nil {
			t.Fatal(err)
		}
	}
	sweep(t0.Add(SessionRetention - time.Millisecond))
	// To list a session is no use of it.
	if labels, err := s.SessionLabels(ctx, []string{"claude:old", "claude:used", "claude:none"}); err != nil || len(labels) != 2 || labels["claude:old"] != "alice" {
		t.Fatalf("%v %v", labels, err)
	}
	sweep(t0.Add(SessionRetention))
	wantSession(t, s, "claude:old", "", false)
	wantSession(t, s, "claude:used", "alice", true)
}

func TestALookupThatRenewsASessionNeverUndoesARename(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	ctx := t.Context()
	if err := s.NameSession(ctx, "claude:1", "old", t0); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(25 * time.Hour)
	s.testHook = func(point string) error {
		if point != "session:renew" {
			return nil
		}
		s.testHook = nil
		return s.NameSession(ctx, "claude:1", "new", later)
	}
	if _, _, err := s.SessionName(ctx, "claude:1", later); err != nil {
		t.Fatal(err)
	}
	wantSession(t, s, "claude:1", "new", true)
}

func TestAskingForTheNameOfASessionKeepsItFromBeingSwept(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	if err := s.NameSession(t.Context(), "claude:1", "alice", t0); err != nil {
		t.Fatal(err)
	}
	for day := range 40 {
		at := t0.Add(time.Duration(day) * 25 * time.Hour)
		if l, _, err := s.SessionName(t.Context(), "claude:1", at); err != nil || l != "alice" {
			t.Fatalf("day %d: %q %v", day, l, err)
		}
		if _, err := s.ExpireText(t.Context(), at, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAReceiptIsStoredAsListed(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	if err := s.Show(context.Background(), "alice", testRoom, []Shown{{Key: "k", Version: "v", Msg: "m"}}); err != nil {
		t.Fatal(err)
	}
	var how int
	if err := s.db.QueryRow(`SELECT how FROM shown WHERE agent = 'alice' AND key = 'k'`).Scan(&how); err != nil || how != 0 {
		t.Fatalf("how = %d, %v; want 0, listed", how, err)
	}
}
