package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func signedBy(t *testing.T, k *core.PrivateKey, f core.RecordFields) *core.VerifiedRecord {
	t.Helper()
	f.Kind, f.Agent, f.Text = core.KindMessage, "agent", "x"
	r, err := core.NewRecord(k, f)
	if err != nil {
		t.Fatal(err)
	}
	v, err := r.Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func placeUnbounded(t *testing.T, n *lnode, recs ...*core.VerifiedRecord) {
	t.Helper()
	_, err := n.st.Exchange(context.Background(), recs[0].Fields().Room, 0, func(tx *store.Tx) error {
		plan := func(*store.Reader) (store.RecordPlan, error) { return store.RecordPlan{Now: *n.clock}, nil }
		tx.DeferHeads(true)
		defer tx.DeferHeads(false)
		for _, r := range recs {
			if out, err := tx.PutRecordPlanned(r, 0, plan); err != nil || out != store.OutcomeStored {
				return fmt.Errorf("put: %s %v", out, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type mergeScene struct {
	k        *core.PrivateKey
	branches []*core.VerifiedRecord
	merge    *core.VerifiedRecord
	later    []string
}

func newMergeScene(t *testing.T, a, src, dst *pnode, room, name string, dstHolds int) mergeScene {
	t.Helper()
	seed := sha256.Sum256([]byte(name))
	sc := mergeScene{k: derive(seed[:])}
	a.change(room, Change{Kind: core.EntryAdd, Target: sc.k.NodeID(), Name: name[:3], History: true})
	src.pull(room, a.lnode)
	dst.pull(room, a.lnode)
	var links []core.Link
	for i := 0; i <= store.MaxHeadsPerAuthor; i++ {
		v := signedBy(t, sc.k, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x100+i), Seq: 1, Created: *a.clock})
		sc.branches = append(sc.branches, v)
		links = append(links, core.Link{Epoch: v.Fields().Epoch, Seq: 1, ID: v.ID()})
	}
	for _, v := range sc.branches[:store.MaxHeadsPerAuthor] {
		if out := src.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
	}
	for _, v := range sc.branches[:dstHolds] {
		if out := dst.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
	}
	placeUnbounded(t, src.lnode, sc.branches[store.MaxHeadsPerAuthor])
	sc.merge = signedBy(t, sc.k, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x200), Seq: 1, Links: links, Created: *a.clock})
	if out := src.take(sc.merge); out != store.OutcomeStored {
		t.Fatalf("take merge: %s", out)
	}
	prev := sc.merge.ID()
	for i := int64(2); i <= 3; i++ {
		v := signedBy(t, sc.k, core.RecordFields{Room: room, Epoch: sc.merge.Fields().Epoch, Seq: i, Prev: prev, Created: *a.clock})
		if out := src.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
		prev = v.ID()
		sc.later = append(sc.later, prev)
	}
	return sc
}

func (sc mergeScene) wantScene(t *testing.T, n *pnode, room string) {
	t.Helper()
	for _, id := range append([]string{sc.merge.ID(), sc.branches[store.MaxHeadsPerAuthor].ID()}, sc.later...) {
		if _, ok := n.held(room, id); !ok {
			t.Fatalf("%s is not held", id[:8])
		}
	}
	var over bool
	if _, err := n.st.Exchange(context.Background(), room, 0, func(tx *store.Tx) (err error) {
		over, err = tx.OverHeads(room, []string{sc.k.NodeID()})
		return err
	}); err != nil || over {
		t.Fatalf("over the bound after the merge: %v %v", over, err)
	}
}

func TestAMergeThatLinksARefusedBranchIsPlacedWithItInOnePage(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	sc := newMergeScene(t, a, a, b, room, "merge of refused branch", 8)
	a.x.pageLimit = 2
	for round := 0; round < 4; round++ {
		if _, ok := b.held(room, sc.later[len(sc.later)-1]); ok {
			break
		}
		if _, err := b.pullFrom(room, a, PullOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	sc.wantScene(t, b, room)
}

func TestAMergeThatLinksARefusedBranchIsPlacedWithItInAnOffer(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	sc := newMergeScene(t, a, b, a, room, "merge of refused branch in an offer", store.MaxHeadsPerAuthor)
	for round := 0; round < 4; round++ {
		if _, ok := a.held(room, sc.later[len(sc.later)-1]); ok {
			break
		}
		if _, err := b.pullFrom(room, a, PullOpts{Offer: true}); err != nil {
			t.Fatal(err)
		}
	}
	sc.wantScene(t, a, room)
}

func TestAnAuthorOverTheBoundBeforeDoesNotBlockAnotherAuthorsMerge(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	sc := newMergeScene(t, a, a, b, room, "merge beside a legacy author", store.MaxHeadsPerAuthor)
	seed := sha256.Sum256([]byte("legacy author"))
	old := derive(seed[:])
	a.change(room, Change{Kind: core.EntryAdd, Target: old.NodeID(), Name: "old", History: true})
	b.pull(room, a.lnode)
	var legacy []*core.VerifiedRecord
	for i := 0; i <= store.MaxHeadsPerAuthor+1; i++ {
		legacy = append(legacy, signedBy(t, old, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x400+i), Seq: 1, Created: *a.clock}))
	}
	placeUnbounded(t, b.lnode, legacy...)
	if _, err := b.pullFrom(room, a, PullOpts{}); err != nil {
		t.Fatal(err)
	}
	sc.wantScene(t, b, room)
}

func TestABranchWithoutItsMergeIsStillRefusedInAPage(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	seed := sha256.Sum256([]byte("branch without merge"))
	k := derive(seed[:])
	a.change(room, Change{Kind: core.EntryAdd, Target: k.NodeID(), Name: "wr", History: true})
	b.pull(room, a.lnode)
	var ids []string
	for i := 0; i <= store.MaxHeadsPerAuthor; i++ {
		v := signedBy(t, k, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x100+i), Seq: 1, Created: *a.clock})
		ids = append(ids, v.ID())
		if i < store.MaxHeadsPerAuthor {
			if out := a.take(v); out != store.OutcomeStored {
				t.Fatalf("take: %s", out)
			}
		} else {
			placeUnbounded(t, a.lnode, v)
		}
	}
	b.pullFrom(room, a, PullOpts{})
	held := 0
	for _, id := range ids {
		if _, ok := b.held(room, id); ok {
			held++
		}
	}
	if held != store.MaxHeadsPerAuthor {
		t.Fatalf("receiver holds %d of the branches, want %d", held, store.MaxHeadsPerAuthor)
	}
}

func TestAHomeWithManyOwnHeadsStillReportsTheLinkLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		heads int
		long  bool
		want  string
	}{{100, true, "header"}, {101, false, "branches"}} {
		r := newRig(t)
		var recs []*core.VerifiedRecord
		for i := 1; i <= tc.heads; i++ {
			f := core.RecordFields{Room: mRoom, Epoch: fmt.Sprintf("%016x", i+1000), Seq: 1, Created: r.now}
			f.Kind, f.Agent, f.Text = core.KindMessage, "alice", "restored"
			rec, err := core.NewRecord(r.key, f)
			if err != nil {
				t.Fatal(err)
			}
			v, err := rec.Verified(testKeys)
			if err != nil {
				t.Fatal(err)
			}
			recs = append(recs, v)
		}
		_, err := r.st.Exchange(t.Context(), mRoom, 0, func(tx *store.Tx) error {
			tx.DeferHeads(true)
			defer tx.DeferHeads(false)
			for _, v := range recs {
				if out, err := tx.PutRecordPlanned(v, 0, func(*store.Reader) (store.RecordPlan, error) {
					return store.RecordPlan{Now: r.now}, nil
				}); err != nil || out != store.OutcomeStored {
					return fmt.Errorf("put: %s %v", out, err)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		to := r.to("bob")
		if tc.long {
			for j := 1; j < core.MaxTo; j++ {
				to = append(to, core.Addressee{Node: r.m.ID, Agent: fmt.Sprintf("agent-%02d", j)})
			}
		}
		_, err = r.m.Send(t.Context(), Draft{Room: mRoom, Agent: "alice", Text: "personal", To: to})
		var refusal *UserError
		if !errors.As(err, &refusal) || refusal.CodeOf() != ErrorTooLarge || !strings.Contains(err.Error(), "history") ||
			!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "everyone") {
			t.Errorf("%d heads: %v", tc.heads, err)
		}
	}
}

func TestAGrantOverTheHeadLimitOfAHomeFromBeforeTheBoundNamesTheAuthor(t *testing.T) {
	t.Parallel()
	a, _, room := twoAdmins(t)
	c := newLNode(t, "c", a.clock)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea"})
	var recs []*core.VerifiedRecord
	for i := 0; i <= store.MaxHeadsPerAuthor; i++ {
		recs = append(recs, signedBy(t, c.key, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x300+i), Seq: 1, Created: *a.clock}))
	}
	placeUnbounded(t, a, recs...)
	e := newLNode(t, "e", a.clock)
	q := a.propose(room, Change{Kind: core.EntryAdd, Target: e.id, Name: "eee"})
	signs := a.r.signs
	_, err := a.r.Confirm(context.Background(), q.ID, true, ConfirmOpts{})
	if err == nil || !strings.Contains(err.Error(), short(c.id)) || a.r.signs != signs {
		t.Fatalf("over the head limit: %v", err)
	}
}
