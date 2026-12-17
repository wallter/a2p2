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

// signedBy makes a verified record of k in room.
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

// placeUnbounded stores recs on n as a machine that held them from before
// the bound (a home of schema 25) or took them in one page with their merge.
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

// A receiver that holds 16 heads of a writer refuses a 17th branch, but a
// merge that links the branch comes in the same page: the page is kept as
// a whole, the receiver ends with one head, and what the merged stream
// writes later is delivered. Pages of two records cut the sender's records
// between branches and merge; a round that begins again puts them together.
func TestAMergeThatLinksARefusedBranchIsPlacedWithItInOnePage(t *testing.T) {
	a, b, _, room := pairWithHistory(t)
	seed := sha256.Sum256([]byte("merge of refused branch"))
	k := derive(seed[:])
	a.change(room, Change{Kind: core.EntryAdd, Target: k.NodeID(), Name: "wr", History: true})
	b.pull(room, a.lnode)

	var links []core.Link
	var branches []*core.VerifiedRecord
	for i := 0; i <= store.MaxHeadsPerAuthor; i++ { // 17 branches that link nothing
		v := signedBy(t, k, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x100+i), Seq: 1, Created: *a.clock})
		branches = append(branches, v)
		links = append(links, core.Link{Epoch: v.Fields().Epoch, Seq: 1, ID: v.ID()})
	}
	for _, v := range branches[:store.MaxHeadsPerAuthor] {
		if out := a.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
	}
	for _, v := range branches[:8] { // b holds half of them
		if out := b.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
	}
	placeUnbounded(t, a.lnode, branches[store.MaxHeadsPerAuthor]) // a holds the 17th as it held it before the bound
	merge := signedBy(t, k, core.RecordFields{Room: room, Epoch: fmt.Sprintf("%016x", 0x200), Seq: 1, Links: links, Created: *a.clock})
	if out := a.take(merge); out != store.OutcomeStored {
		t.Fatalf("take merge: %s", out)
	}
	var later []string
	prev := merge.ID()
	for i := int64(2); i <= 3; i++ {
		v := signedBy(t, k, core.RecordFields{Room: room, Epoch: merge.Fields().Epoch, Seq: i, Prev: prev, Created: *a.clock})
		if out := a.take(v); out != store.OutcomeStored {
			t.Fatalf("take: %s", out)
		}
		prev = v.ID()
		later = append(later, prev)
	}

	a.x.pageLimit = 2
	for round := 0; round < 4; round++ {
		if _, ok := b.held(room, later[len(later)-1]); ok {
			break
		}
		if _, err := b.pullFrom(room, a, PullOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range append([]string{merge.ID(), branches[store.MaxHeadsPerAuthor].ID()}, later...) {
		if _, ok := b.held(room, id); !ok {
			t.Fatalf("%s is not held by the receiver", id[:8])
		}
	}
	var over bool
	if _, err := b.st.Exchange(context.Background(), room, 0, func(tx *store.Tx) (err error) {
		over, err = tx.OverHeads(room)
		return err
	}); err != nil || over {
		t.Fatalf("over the bound after the merge: %v %v", over, err)
	}
}

// With no merge in the page, the 17th branch is still refused when the
// page is placed as a whole.
func TestABranchWithoutItsMergeIsStillRefusedInAPage(t *testing.T) {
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

// A home of schema 25 can hold more heads of one author than the bound:
// the local writer still links them all, up to its own limit, and says
// what to do when it cannot, keeping the intended audience.
func TestAHomeWithManyOwnHeadsStillReportsTheLinkLimit(t *testing.T) {
	for _, tc := range []struct {
		heads int
		long  bool // a recipient list that fills the header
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

// A grant cannot name more than 16 heads of one author. A home that holds
// more (from before the bound) says which machine, and signs nothing.
func TestAGrantOverTheHeadLimitOfAHomeFromBeforeTheBoundNamesTheAuthor(t *testing.T) {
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
