package node

import (
	"bytes"
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// A gap near the cursor must not decode a whole stream on every wait.
// Repair must still expose every following position in order.
func TestInboxStopsReadingAheadAtMissingText(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	peer := preregPeer()
	const epoch = "00000000000000f1"
	first := r.chain(peer, "", 1, 1, func(int64) core.RecordFields { return core.RecordFields{} })
	full, err := core.NewRecord(peer, core.RecordFields{Room: mRoom, Epoch: epoch, Seq: 2, Prev: first,
		Kind: core.KindMessage, Agent: "lead", Created: r.now, Text: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(record *core.Record) {
		t.Helper()
		v, err := record.Verified(testKeys)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.st.PutRecord(ctx, v, store.PutOpts{Now: r.now, MayRead: true}); err != nil {
			t.Fatal(err)
		}
	}
	put(full.WithoutBody())
	third := r.put(peer, core.RecordFields{Epoch: epoch, Seq: 3, Prev: full.ID(), Kind: core.KindMessage, Agent: "lead", Text: "later"})
	ids := benchBulkFill(t, r.path, mRoom, third, 323)
	err = r.m.view(ctx, mRoom, func(v *roomView) error {
		g, err := v.agent("bob")
		if err != nil {
			return err
		}
		es, ws, err := v.listing(g, "bob", nil)
		if err != nil {
			return err
		}
		if len(es) != 1 || es[0].ID != first || len(ws) != 1 || ws[0].Reason != WaitText || ws[0].At != full.ID() {
			t.Fatalf("got %d entries, waits %+v", len(es), ws)
		}
		if got := v.rd.RecordsRead(); got > 1+walkBatch {
			t.Fatalf("read %d records for one message followed by missing text, want at most %d", got, 1+walkBatch)
		}
		t.Logf("decoded %d records before blocking", v.rd.RecordsRead())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	put(full)
	v, err := r.m.Inbox(ctx, mRoom, "bob")
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{first, full.ID()}, ids...)
	if len(v.Entries) != len(want) || len(v.Waiting) != 0 {
		t.Fatalf("after repair: %d entries, waits %+v", len(v.Entries), v.Waiting)
	}
	for i, id := range want {
		if v.Entries[i].ID != id {
			t.Fatalf("position %d got %s want %s", i+1, v.Entries[i].ID, id)
		}
	}
}

// A read beyond the cursor, a replacement and a handled report must all
// survive the batch lookup. Other agents still get their own view.
func TestInboxBatchKeepsPerAgentReadsAndReferences(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, text := range []string{"first", "confirmed", "edit", "handled", "a", "b", "c", "d"} {
		r.send("alice", Draft{Text: text, AskHandled: true})
	}
	es := r.inbox("bob")
	r.seen("bob", es[1:2])
	if _, err := r.m.Replace(ctx, mRoom, "alice", es[2].ID, "edited"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Handled(ctx, mRoom, "bob", es[3].ID, ""); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, r.read("bob"), "message:first", "message:edited", "message:a", "message:b", "message:c", "message:d")
	wantKinds(t, r.inbox("bob"))
	wantKinds(t, r.inbox("carol"), "message:first", "message:confirmed", "message:edited", "message:handled", "message:a", "message:b", "message:c", "message:d")
}

// A peer page needs the exact signed bytes even if an inbox walk has
// already cached the same position in this transaction.
func TestPeerPageAfterLocalWalkKeepsOriginalBytes(t *testing.T) {
	r := newRig(t)
	peer := preregPeer()
	const epoch = "00000000000000f1"
	first := r.chain(peer, "", 1, 1, func(int64) core.RecordFields { return core.RecordFields{} })
	msg := r.put(peer, core.RecordFields{Epoch: epoch, Seq: 2, Prev: first, Kind: core.KindMessage, Agent: "lead", Text: "second"})
	k := streamKey{msg.Author(), epoch}
	err := r.m.view(t.Context(), mRoom, func(v *roomView) error {
		local, err := v.readAt(k, 2)
		if err != nil {
			return err
		}
		if local == nil || local.wire != nil || local.id != msg.ID() || local.f.Text != "second" {
			t.Fatal("local walk needs fields only")
		}
		full, err := v.at(k, 2, 1)
		if err != nil {
			return err
		}
		if full != local || full.wire == nil {
			t.Fatal("peer read did not upgrade the cached record")
		}
		if !bytes.Equal((pageItem{full, true}).wire(), msg.Wire()) || !bytes.Equal((pageItem{full, false}).wire(), msg.WithoutBody().Wire()) {
			t.Fatal("peer bytes changed")
		}
		reads := v.rd.RecordsRead()
		if again, err := v.readAt(k, 2); err != nil || again != full || v.rd.RecordsRead() != reads {
			t.Fatal("local read missed full record")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPeerPageAfterLocalEditLookupKeepsOriginalBytes(t *testing.T) {
	r := newRig(t)
	peer := preregPeer()
	const epoch = "00000000000000f1"
	first := r.chain(peer, "", 1, 1, func(int64) core.RecordFields { return core.RecordFields{} })
	edit := r.put(peer, core.RecordFields{Epoch: epoch, Seq: 2, Prev: first, Kind: core.KindReplace,
		Agent: "lead", Ref: first, Version: 1, Text: "edited"})
	k := streamKey{edit.Author(), epoch}
	if err := r.m.view(t.Context(), mRoom, func(v *roomView) error {
		full, err := v.at(k, 2, 1)
		if err != nil {
			return err
		}
		refs, err := v.refs(first)
		if err != nil {
			return err
		}
		if len(refs) != 1 || refs[0] != full || full.wire == nil {
			t.Fatal("local lookup discarded cached peer bytes")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err := r.m.view(t.Context(), mRoom, func(v *roomView) error {
		refs, err := v.refs(first)
		if err != nil {
			return err
		}
		if len(refs) != 1 || refs[0].wire != nil || refs[0].id != edit.ID() || refs[0].f.Text != "edited" {
			t.Fatal("local reference lookup needs only the edit fields")
		}
		full, err := v.at(k, 2, 1)
		if err != nil {
			return err
		}
		if full != refs[0] || full.wire == nil || !bytes.Equal(full.wire.Wire(), edit.Wire()) {
			t.Fatal("peer read did not recover the original signed edit")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
