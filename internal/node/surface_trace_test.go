package node

import (
	"fmt"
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
	if err != nil || !trace.Saved || trace.Reason != store.ReasonExpired || len(trace.To) != 1 || trace.To[0].EditRead != nil {
		t.Fatalf("trace of expired edit: %+v, err %v", trace, err)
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

func TestTraceKeepsHiddenAuthorsOutByFullID(t *testing.T) {
	a, _, id := shrinkAdmitted(t)
	s, err := OpenSurface(t.Context(), a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if tr, err := s.Trace(t.Context(), id); err != ErrNotHeld || tr.Saved {
		t.Fatalf("hidden trace: %+v, %v", tr, err)
	}
}

func TestTraceDecodesOnlyTargetAndReferences(t *testing.T) {
	e := newSurf(t)
	agent := e.agent("alice")
	e.send(SendInput{Agent: agent, Text: "unrelated stream head"})
	msg := e.send(SendInput{Agent: agent, Text: "first"})
	check := func(want int) {
		t.Helper()
		kept := 0
		keepHook = func() { kept++ }
		defer func() { keepHook = nil }()
		tr, err := e.s.Trace(t.Context(), msg.ID)
		if err != nil || tr.Reason != store.ReasonLive || kept != want {
			t.Fatalf("trace decoded %d records, want %d: %+v, %v", kept, want, tr, err)
		}
	}
	check(1)
	e.send(SendInput{Agent: agent, Replaces: msg.ID, Text: "second"})
	check(2)
}

// Keep the target fixed while 128 other author epochs share its room.
// All records are signed and stored before the timed lookups.
func BenchmarkTraceManyStreams(b *testing.B) {
	e := newSurf(b)
	m := e.send(SendInput{Agent: e.agent("alice"), Text: "original"})
	seedOtherStreams(b, e, 128)
	b.ReportAllocs()
	for b.Loop() {
		tr, err := e.s.Trace(b.Context(), m.ID)
		if err != nil || tr.Reason != store.ReasonLive {
			b.Fatalf("trace %+v %v", tr, err)
		}
	}
}

func BenchmarkTraceText(b *testing.B) {
	for _, tc := range []struct {
		name  string
		edits int
	}{{"original", 0}, {"edited", 8}} {
		b.Run(tc.name, func(b *testing.B) {
			e := newSurf(b)
			agent := e.agent("alice")
			msg := e.send(SendInput{Agent: agent, Text: "Build started"})
			for range tc.edits {
				e.send(SendInput{Agent: agent, Replaces: msg.ID, Text: "Build progress"})
			}
			b.ReportAllocs()
			for b.Loop() {
				tr, err := e.s.Trace(b.Context(), msg.ID)
				if err != nil || tr.Reason != store.ReasonLive || len(tr.Files) != 0 {
					b.Fatalf("trace: %+v, %v", tr, err)
				}
			}
		})
	}
}

// A4, L1. A text-only original does not rule out a later attachment.
// Trace must follow the winning version, even when the file is still held.
func TestTraceFollowsAttachmentsAddedAndRemovedByEdits(t *testing.T) {
	ctx := t.Context()
	ns := filesNet(t, "a", "b")
	a := ns[0]
	room := fileRoom(t, a, ns[1])
	a.askFirst(room, false)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	msg := a.send(room, "alice", "report pending")
	check := func(id, reason, name string) {
		t.Helper()
		tr, err := s.Trace(ctx, id)
		if err != nil || tr.Reason != reason {
			t.Fatalf("trace reason %q, error %v", tr.Reason, err)
		}
		if name == "" {
			if len(tr.Files) != 0 {
				t.Fatalf("unexpected files: %+v", tr.Files)
			}
		} else if len(tr.Files) != 1 || tr.Files[0].Name != name || tr.Files[0].State != FileStateHere {
			t.Fatalf("want local %q, got %+v", name, tr.Files)
		}
	}
	check(msg, store.ReasonLive, "")
	if r := a.ask(room, msg, writeSource(t, "report.txt", "done")); r.State != RequestSent || r.Message != msg {
		t.Fatalf("attach: %+v", r)
	}
	// A trace with attachments must still read the peer's copy report.
	b := ns[1]
	b.pullAll(room, a)
	a.pullAll(room, b)
	tr, err := s.Trace(ctx, msg)
	if err != nil || len(tr.Copies) != 1 || tr.Copies[0].Node != b.id {
		t.Fatalf("copy report with attachment: %+v, %v", tr.Copies, err)
	}
	check(msg, store.ReasonLive, "report.txt")
	if _, err := a.m.Replace(ctx, room, "alice", msg, "report removed"); err != nil {
		t.Fatal(err)
	}
	check(msg, store.ReasonLive, "")

	original := a.ask(room, "", writeSource(t, "draft.txt", "draft"))
	if original.State != RequestSent {
		t.Fatalf("original: %+v", original)
	}
	check(original.Message, store.ReasonLive, "draft.txt")
	if _, err := a.m.Withdraw(ctx, room, "alice", original.Message); err != nil {
		t.Fatal(err)
	}
	check(original.Message, store.ReasonWithdrawn, "")
}

func BenchmarkTraceRecipients(b *testing.B) {
	for _, n := range []int{1, core.MaxTo} {
		b.Run(fmt.Sprintf("local-%d", n), func(b *testing.B) {
			e := newSurf(b)
			to := make([]string, n)
			for i := range to {
				to[i] = e.agent(fmt.Sprintf("reader-%02d", i))
			}
			msg := e.send(SendInput{Agent: e.agent("alice"), Text: "Build done", To: to})
			e.read(to[0])
			b.ReportAllocs()
			for b.Loop() {
				tr, err := e.s.Trace(b.Context(), msg.ID)
				if err != nil || len(tr.To) != n || !tr.To[0].Read {
					b.Fatalf("recipients: %+v, %v", tr.To, err)
				}
			}
		})
	}
}

// A first read of an edited message uses the original key. Later
// replacement notices have their own keys. Only the winning version counts.
func TestTraceFollowsEditReceipts(t *testing.T) {
	e := newSurf(t)
	author, reader := e.agent("author"), e.agent("reader")
	msg := e.send(SendInput{Agent: author, To: []string{reader}, Text: "one"})
	check := func(read, edit bool) {
		t.Helper()
		tr, err := e.s.Trace(t.Context(), msg.ID)
		if err != nil || len(tr.To) != 1 || tr.To[0].Read != read || tr.To[0].EditRead == nil || *tr.To[0].EditRead != edit {
			t.Fatalf("want read %t edit %t, got %+v, %v", read, edit, tr.To, err)
		}
	}
	e.send(SendInput{Agent: author, Replaces: msg.ID, Text: "two"})
	check(false, false)
	e.read(reader)
	check(true, true)
	for _, text := range []string{"three", "four"} {
		e.send(SendInput{Agent: author, Replaces: msg.ID, Text: text})
		page := e.inbox(reader)
		check(true, false)
		e.confirmPage(reader, page)
		check(true, true)
	}
}
