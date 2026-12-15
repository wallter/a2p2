package node

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestTraceReportsCurrentTextAfterAnEditExpires(t *testing.T) {
	e := newSurf(t)
	now := time.Now().UTC().Truncate(time.Second)
	e.now = func() time.Time { return now }
	e.restart()
	a, b := e.agent("alice"), e.agent("bob")
	msg := e.send(SendInput{Agent: a, Text: "original", To: []string{b}})
	// An earlier clock on the edit makes it expire before the original.
	now = now.Add(-time.Hour)
	e.send(SendInput{Agent: a, Replaces: msg.ID, Text: "edited"})
	now = now.Add(store.Retention + time.Minute)
	if err := e.s.m.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	if es := e.inbox(b); len(es) != 1 || es[0].Kind != EntryExpired || !es[0].Edited {
		t.Fatalf("expected an expired edit, got %+v", es)
	}
	trace, err := e.s.Trace(t.Context(), msg.ID)
	if err != nil || !trace.Saved || trace.Reason != store.ReasonExpired {
		t.Fatalf("trace of expired edit: saved %v, reason %q, err %v", trace.Saved, trace.Reason, err)
	}
}

func TestTraceDistinguishesWithdrawnAndExpiredText(t *testing.T) {
	e := newSurf(t)
	now := time.Now().UTC().Truncate(time.Second)
	e.now = func() time.Time { return now }
	e.restart()
	alice := e.agent("alice")
	check := func(id, reason string) {
		t.Helper()
		got, err := e.s.Trace(t.Context(), id)
		if err != nil || !got.Saved || got.Reason != reason {
			t.Fatalf("want %s, got saved %v, reason %q, err %v", reason, got.Saved, got.Reason, err)
		}
	}
	m := e.send(SendInput{Agent: alice, Text: "first"})
	check(m.ID, store.ReasonLive)
	e.send(SendInput{Agent: alice, Replaces: m.ID})
	check(m.ID, store.ReasonWithdrawn)
	old := e.send(SendInput{Agent: alice, Text: "second"})
	now = now.Add(store.Retention + time.Minute)
	if err := e.s.m.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(old.ID, store.ReasonExpired)
}

func TestTraceWaitsForMissingEdit(t *testing.T) {
	e := newSurf(t)
	m := e.send(SendInput{Agent: e.agent("alice"), Text: "original"})
	now := time.Now()
	edit, err := core.NewRecord(e.key, core.RecordFields{Room: e.s.LocalRoom(), Epoch: "00000000000000e2", Seq: 1,
		Kind: core.KindReplace, Agent: "alice", Created: now, Ref: m.ID, Version: 1, Text: "updated"})
	if err != nil {
		t.Fatal(err)
	}
	header, err := edit.WithoutBody().Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := e.st.PutRecord(t.Context(), header, store.PutOpts{Now: now, MayRead: true}); err != nil || out != store.OutcomeStored {
		t.Fatalf("edit header: %s %v", out, err)
	}
	tr, err := e.s.Trace(t.Context(), m.ID)
	if err != nil || !tr.Saved || tr.Reason != store.ReasonMissing {
		t.Fatalf("trace of missing edit: saved %v, reason %q, err %v", tr.Saved, tr.Reason, err)
	}
	full, err := edit.Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := e.st.PutRecord(t.Context(), full, store.PutOpts{Now: now, MayRead: true}); err != nil || out != store.OutcomeRepaired {
		t.Fatalf("edit body: %s %v", out, err)
	}
	tr, err = e.s.Trace(t.Context(), m.ID)
	if err != nil || !tr.Saved || tr.Reason != store.ReasonLive {
		t.Fatalf("trace after receiving edit: saved %v, reason %q, err %v", tr.Saved, tr.Reason, err)
	}
}

func TestTraceKeepsOriginalExpiryWithANewerEdit(t *testing.T) {
	e := newSurf(t)
	now := time.Now().UTC().Truncate(time.Second)
	e.now = func() time.Time { return now }
	e.restart()
	a, b := e.agent("alice"), e.agent("bob")
	msg := e.send(SendInput{Agent: a, Text: "original", To: []string{b}})
	now = now.Add(time.Hour)
	e.send(SendInput{Agent: a, Replaces: msg.ID, Text: "edited"})
	now = now.Add(store.Retention - time.Minute)
	if err := e.s.m.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	if es := e.inbox(b); len(es) != 1 || es[0].Kind != EntryExpired {
		t.Fatalf("expected the original expiry to apply, got %+v", es)
	}
	tr, err := e.s.Trace(t.Context(), msg.ID)
	if err != nil || tr.Reason != store.ReasonExpired {
		t.Fatalf("trace of expired original: reason %q, err %v", tr.Reason, err)
	}
}
