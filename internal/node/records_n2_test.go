package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (r *rig) putBackdated(msg, epoch string, v int64, text string, left time.Duration) string {
	r.t.Helper()
	rec, err := core.NewRecord(r.key, core.RecordFields{Room: mRoom, Epoch: epoch, Seq: 1, Created: r.now.Add(-store.Retention + left),
		Kind: core.KindReplace, Agent: "alice", Ref: msg, Version: v, Text: text})
	if err != nil {
		r.t.Fatal(err)
	}
	vr, err := rec.Verified(testKeys)
	if err != nil {
		r.t.Fatal(err)
	}
	if out, err := r.st.PutRecord(context.Background(), vr, store.PutOpts{Now: r.now, MayRead: true}); err != nil || out != store.OutcomeStored {
		r.t.Fatalf("put the replacement: %s %v", out, err)
	}
	return vr.ID()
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

func TestAReplyWithoutAVersionToTextReplacedSinceTheReadIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "May I delete the staging database?"})
	r.read("bob")
	r.tick()
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "May I delete the production database?"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q}); !errors.Is(err, ErrReplyTextChanged) {
		t.Fatalf("reply without a version after a confirmed read and a replacement: %v, want %v", err, ErrReplyTextChanged)
	}

	q2 := r.send("alice", Draft{To: r.to("bob"), Text: "May I read the logs?"})
	r.inbox("bob")
	r.tick()
	if _, err := r.m.Replace(ctx, mRoom, "alice", q2, "May I delete the logs?"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q2}); !errors.Is(err, ErrReplyTextChanged) {
		t.Fatalf("reply without a version after a listing and a replacement: %v, want %v", err, ErrReplyTextChanged)
	}
}

func TestAReplyWithoutAVersionGoesThroughOnceTheNewTextIsShownOrWhenNothingWasShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob", "dave"), Text: "v0"})
	r.read("bob")
	r.tick()
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "dave", Text: "unread", ReplyTo: q}); err != nil {
		t.Fatalf("reply by an addressee never shown the message: %v", err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "carol", Text: "not mine", ReplyTo: q}); err != nil {
		t.Fatalf("reply by an agent the message is not addressed to: %v", err)
	}
	r.inbox("bob")
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q}); err != nil {
		t.Fatalf("reply once the new text was shown: %v", err)
	}
}
