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

func TestAHandledReportOrReplyToAVersionReplacedSinceTheReadIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "May I delete the staging database?"})
	shown := r.inbox("bob")
	r.tick()
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "May I delete the production database?"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); !errors.Is(err, ErrNotAllowed) || !errors.Is(err, ErrAckTextChanged) {
		t.Fatalf("handled after a replacement since the read: %v, want %v", err, ErrAckTextChanged)
	}
	_, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q, ReplyVersion: shown[0].Version})
	if !errors.Is(err, ErrReplyTextChanged) {
		t.Fatalf("reply to the version shown before the replacement: %v, want %v", err, ErrReplyTextChanged)
	}

	q2 := r.send("alice", Draft{To: r.to("bob"), Text: "May I read the logs?"})
	r.read("bob")
	r.tick()
	if _, err := r.m.Replace(ctx, mRoom, "alice", q2, "May I delete the logs?"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q2, ""); !errors.Is(err, ErrAckTextChanged) {
		t.Fatalf("handled after a confirmed read and a replacement: %v", err)
	}
}

func TestAHandledReportOrReplyAfterTheNewTextIsShownGoesThrough(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "v0"})
	r.read("bob")
	r.tick()
	v1, err := r.m.Replace(ctx, mRoom, "alice", q, "v1")
	if err != nil {
		t.Fatal(err)
	}
	es := r.inbox("bob")
	if len(es) != 1 || es[0].Kind != EntryReplaced || es[0].Version != v1.ID {
		t.Fatalf("inbox %+v, want the replacement", es)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); err != nil {
		t.Fatalf("handled once the new text was shown: %v", err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q, ReplyVersion: v1.ID}); err != nil {
		t.Fatalf("reply to the version shown: %v", err)
	}

	m := r.send("alice", Draft{To: r.to("bob"), Text: "plain"})
	r.inbox("bob")
	if _, err := r.m.Handled(ctx, mRoom, "bob", m, ""); err != nil {
		t.Fatalf("handled a plain message: %v", err)
	}
}

func TestReceiptsOfAReadAreKeptOnlyForTheGenerationItSaw(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	r.send("alice", Draft{To: r.to("bob"), Text: "hi"})
	v, err := r.m.Inbox(ctx, mRoom, "bob")
	if err != nil || len(v.Entries) != 1 || v.Entries[0].gen == 0 {
		t.Fatalf("inbox %+v %v: want one entry with its generation", v.Entries, err)
	}
	stale := append([]Entry(nil), v.Entries...)
	stale[0].gen++
	if err := r.m.Showed(ctx, mRoom, "bob", stale, true); err != nil {
		t.Fatal(err)
	}
	if res := r.confirm("bob", v.Entries); res[0].Confirmed || res[0].Reason != SeenNotShown {
		t.Fatalf("seen after receipts of another generation: %+v, want %s", res[0], SeenNotShown)
	}

	if err := r.m.Showed(ctx, mRoom, "bob", v.Entries, true); err != nil {
		t.Fatal(err)
	}
	if res := r.confirm("bob", v.Entries); !res[0].Confirmed {
		t.Fatalf("seen after a read of this generation: %+v", res[0])
	}
}

func TestAHandledReportOrReplyWaitsForAReplacementWhoseTextIsMissingUntilItIsRepairedAndShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "May I read the logs?"})
	shown := r.read("bob")
	rec, err := core.NewRecord(r.key, core.RecordFields{Room: mRoom, Epoch: "00000000000000d2", Seq: 1, Created: r.now,
		Kind: core.KindReplace, Agent: "alice", Ref: q, Version: 1, Text: "May I delete the logs?"})
	if err != nil {
		t.Fatal(err)
	}
	header, err := rec.WithoutBody().Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := r.st.PutRecord(ctx, header, store.PutOpts{Now: r.now, MayRead: true}); err != nil || out != store.OutcomeStored {
		t.Fatalf("put header: %s %v", out, err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); !errors.Is(err, ErrAckTextPending) {
		t.Fatalf("handled while the replacement's text is missing: %v, want %v", err, ErrAckTextPending)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "yes", ReplyTo: q, ReplyVersion: shown[0].Version}); !errors.Is(err, ErrReplyTextPending) {
		t.Fatalf("reply while the replacement's text is missing: %v, want %v", err, ErrReplyTextPending)
	}

	full, err := rec.Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.PutRecord(ctx, full, store.PutOpts{Now: r.now, MayRead: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); !errors.Is(err, ErrAckTextChanged) {
		t.Fatalf("handled after the repair, before a read: %v, want %v", err, ErrAckTextChanged)
	}
	es := r.inbox("bob")
	if len(es) != 1 || es[0].Version != full.ID() {
		t.Fatalf("inbox after the repair %+v, want the replacement", es)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); err != nil {
		t.Fatalf("handled once the repaired text was shown: %v", err)
	}
	if _, err := r.m.Send(ctx, Draft{Room: mRoom, Agent: "bob", Text: "no", ReplyTo: q, ReplyVersion: full.ID()}); err != nil {
		t.Fatalf("reply to the repaired version shown: %v", err)
	}
}

func TestAHandledReportOfAnExpiredMessageNeedsItsLiveReplacementShown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	q := r.send("alice", Draft{To: r.to("bob"), Text: "v0"})
	plain := r.send("alice", Draft{To: r.to("bob"), Text: "plain"})
	gone := r.send("alice", Draft{To: r.to("bob"), Text: "taken back"})
	r.read("bob")
	r.now = r.now.Add(store.Retention - time.Hour)
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Withdraw(ctx, mRoom, "alice", gone); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(2 * time.Hour)
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); !errors.Is(err, ErrAckTextChanged) {
		t.Fatalf("handled with only the expired text shown: %v, want %v", err, ErrAckTextChanged)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", plain, ""); err != nil {
		t.Fatalf("handled an expired message never replaced: %v", err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", gone, ""); err != nil {
		t.Fatalf("handled a withdrawn message: %v", err)
	}
	r.inbox("bob")
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); err != nil {
		t.Fatalf("handled once the replacement was shown: %v", err)
	}

	r = newRig(t)
	q = r.send("alice", Draft{To: r.to("bob"), Text: "v0"})
	r.inbox("bob")
	r.now = r.now.Add(store.Retention - time.Hour)
	if _, err := r.m.Replace(ctx, mRoom, "alice", q, "w1"); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(2 * time.Hour)
	if err := r.m.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	for _, e := range r.inbox("bob") {
		if e.Text != "" || e.Kind == EntryReplaced {
			t.Fatalf("the inbox of an unconfirmed reader shows the replacement: %+v", e)
		}
	}
	th, err := r.m.Thread(ctx, mRoom, q)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.m.Showed(ctx, mRoom, "bob", th, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", q, ""); err != nil {
		t.Fatalf("handled with every view showing only the expired notice: %v", err)
	}
}
