package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func TestOnlyASweepWithSomethingToDoWritesAndSignals(t *testing.T) {
	t.Parallel()
	s, path := openDurableTest(t)
	ctx := context.Background()
	msg := strings.Repeat("1", 64)
	if _, err := s.IssueWant(ctx, FileWant{Room: testRoom, Msg: msg, Version: msg, SHA384: strings.Repeat("1", 96),
		Author: strings.Repeat("a", 64), At: t0}); err != nil {
		t.Fatal(err)
	}
	// The message the want is for is not held, so the sweep drops the want.
	inbox := s.InboxChanges()
	if _, err := s.SweepFiles(ctx, testRoom, "", t0); err != nil {
		t.Fatal(err)
	}
	if s.InboxChanges() == inbox {
		t.Fatal("a sweep that dropped a want signalled nothing")
	}
	if err := s.Scrub(ctx); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	version := func() (v int64) {
		if err := db.QueryRow(`PRAGMA data_version`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before, changes := version(), s.Changes()
	for name, work := range map[string]func() error{
		"sweep":          func() error { _, err := s.SweepFiles(ctx, testRoom, "", t0); return err },
		"retained sweep": func() error { _, err := s.SweepRetained(ctx, testRoom, "", t0); return err },
		"invite secrets": func() error { _, err := s.SweepInviteSecrets(ctx, t0); return err },
		"text expiry":    func() error { _, err := s.ExpireText(ctx, t0, nil); return err },
		"grants":         func() error { _, err := s.StopGrants(ctx, "", t0); return err },
		"scrub":          func() error { return s.Scrub(ctx) },
	} {
		if err := work(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v := version(); v != before || s.Changes() != changes {
			t.Fatalf("%s with nothing to do wrote: data_version %d (was %d), changes %d (was %d)", name, v, before, s.Changes(), changes)
		}
	}
}
