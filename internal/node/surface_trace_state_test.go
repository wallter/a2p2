package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	_ "modernc.org/sqlite"
)

func putHeaderOnly(t *testing.T, e *surfEnv, created time.Time) string {
	t.Helper()
	rec, err := core.NewRecord(e.key, core.RecordFields{Room: e.s.LocalRoom(), Epoch: "00000000000000e1", Seq: 1,
		Kind: core.KindMessage, Agent: "alice", Created: created, Text: "lost text"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := rec.WithoutBody().Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := e.st.PutRecord(context.Background(), v, store.PutOpts{Now: time.Now(), MayRead: true}); err != nil || out != store.OutcomeStored {
		t.Fatalf("put: %s %v", out, err)
	}
	return rec.ID()
}

func TestTraceSavedMeansTheHeaderIsHeldAndAnUnknownIDIsAnError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newSurf(t)
	e.agent("alice")
	id := putHeaderOnly(t, e, time.Now())
	tr, err := e.s.Trace(ctx, id)
	if err != nil || !tr.Saved || tr.Reason != store.ReasonMissing {
		t.Fatalf("header-only trace: %+v %v", tr, err)
	}
	if _, err := e.s.Trace(ctx, strings.Repeat("b", 32)); !isUser(err) || !strings.Contains(err.Error(), "no message") {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestTraceSaysReadForAnExpiredNoticeConfirmed(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	at := time.Now().Truncate(time.Millisecond)
	e.now = func() time.Time { return at }
	e.restart()
	alice, bob := e.agent("alice"), e.agent("bob")

	live := e.send(SendInput{Agent: alice, Text: "live", To: []string{bob}})
	if es := e.read(bob); len(es) != 1 || es[0].ID != live.ID || es[0].Key != live.ID {
		t.Fatalf("bob's inbox = %+v, want %s", es, live.ID)
	}
	tr, err := e.s.Trace(ctx, live.ID)
	if err != nil || len(tr.To) != 1 || tr.To[0].Agent != bob || !tr.To[0].Read {
		t.Fatalf("control trace = %+v, %v", tr, err)
	}

	old := e.send(SendInput{Agent: alice, Text: "old", To: []string{bob}})
	at = at.Add(store.Retention + time.Minute)
	es := e.read(bob)
	if len(es) != 1 || es[0].Kind != EntryExpired || es[0].Key != "x:"+old.ID {
		t.Fatalf("bob's inbox = %+v, want the expired notice of %s", es, old.ID)
	}
	tr, err = e.s.Trace(ctx, old.ID)
	if err != nil || len(tr.To) != 1 || tr.To[0].Agent != bob {
		t.Fatalf("trace = %+v, %v", tr, err)
	}

	if !tr.To[0].Read {
		t.Fatalf("trace says %s has not read %s, though Seen confirmed its expired notice %q", bob, old.ID, "x:"+old.ID)
	}
}
