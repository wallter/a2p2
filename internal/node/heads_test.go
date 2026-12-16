package node

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// Each restart starts a stream. Keep two records in each so the first
// record cached by load is different from the tip.
func restartChain(t testing.TB, n int) (*rig, core.Link) {
	t.Helper()
	r := newRig(t)
	var links []core.Link
	for i := 1; i <= n; i++ {
		epoch := fmt.Sprintf("%016x", i+1000)
		f := core.RecordFields{Epoch: epoch, Kind: core.KindMessage, Agent: "alice", Text: "first", Links: links}
		first := r.putOwn(f)
		f.Seq, f.Prev, f.Links = 2, first.ID(), nil
		last := r.putOwn(f)
		links = []core.Link{{Epoch: epoch, Seq: 2, ID: last.ID()}}
	}
	return r, links[0]
}

func BenchmarkRestartHeads(b *testing.B) {
	for _, n := range []int{16, 64, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r, want := restartChain(b, n)
			b.ReportAllocs()
			for b.Loop() {
				err := r.m.view(b.Context(), mRoom, func(v *roomView) error {
					got, err := v.ownHeads(r.m.ID)
					if err == nil && (len(got) != 1 || got[0] != want) {
						b.Fatalf("got %v, want %v", got, want)
					}
					return err
				})
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Linking an earlier position cannot cover a later record recovered
// after the restore. The next restart must join both branches.
func TestRestartLinksLateTailAndRestoredBranch(t *testing.T) {
	r, tip := restartChain(t, 8)
	branch := r.putOwn(core.RecordFields{
		Epoch: "00000000000000f1", Kind: core.KindMessage, Agent: "alice", Text: "branch",
		Links: []core.Link{tip},
	})
	late := r.putOwn(core.RecordFields{
		Epoch: tip.Epoch, Seq: tip.Seq + 1, Prev: tip.ID, Kind: core.KindMessage, Agent: "alice", Text: "recovered",
	})
	tail := core.Link{Epoch: tip.Epoch, Seq: tip.Seq + 1, ID: late.ID()}
	// Another author can use the same epoch and cover its own tip.
	other := newTestKey()
	start := r.put(other, core.RecordFields{Epoch: branch.Fields().Epoch, Kind: core.KindMessage, Agent: "eve", Text: "first"})
	r.put(other, core.RecordFields{Epoch: "00000000000000f2", Kind: core.KindMessage, Agent: "eve", Text: "second",
		Links: []core.Link{{Epoch: branch.Fields().Epoch, Seq: 1, ID: start.ID()}},
	})
	r.restart()
	id := r.send("alice", Draft{})
	got := r.record(id).Record.Fields().Links
	want := []core.Link{tail, {Epoch: branch.Fields().Epoch, Seq: 1, ID: branch.ID()}}
	slices.SortFunc(want, func(a, b core.Link) int { return strings.Compare(a.ID, b.ID) })
	if !slices.Equal(got, want) {
		t.Fatalf("links %v, want %v", got, want)
	}
}

// Independent restores can exhaust either the first header's byte
// budget or its link count. Neither failure should suggest a broadcast.
func TestRestartLimitExplainsHistoryWithoutSuggestingBroadcast(t *testing.T) {
	r := newRig(t)
	for i := 1; i <= 101; i++ {
		r.putOwn(core.RecordFields{Epoch: fmt.Sprintf("%016x", i+1000), Kind: core.KindMessage, Agent: "alice", Text: "restored"})
		if i < 100 {
			continue
		}
		want := "branches"
		to := r.to("bob")
		if i == 100 {
			want = "header"
			for j := 1; j < core.MaxTo; j++ {
				to = append(to, core.Addressee{Node: r.m.ID, Agent: fmt.Sprintf("agent-%02d", j)})
			}
		}
		_, err := r.m.Send(t.Context(), Draft{Room: mRoom, Agent: "alice", Text: "personal", To: to})
		var refusal *UserError
		if !errors.As(err, &refusal) || refusal.CodeOf() != ErrorTooLarge || !strings.Contains(err.Error(), "history") || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "everyone") {
			t.Errorf("%d heads: %v", i, err)
		}
	}
}

func TestOversizedHeaderKeepsTheIntendedAudience(t *testing.T) {
	r := newRig(t)
	first := r.send("alice", Draft{})
	var to []core.Addressee
	for i := range core.MaxTo {
		to = append(to, core.Addressee{Node: r.m.ID, Agent: fmt.Sprintf("%056d", i)})
	}
	for _, want := range []string{"header", "recipient list"} {
		_, err := r.m.Send(t.Context(), Draft{Room: mRoom, Agent: "alice", Text: "private", To: to})
		var refusal *UserError
		if !errors.As(err, &refusal) || refusal.CodeOf() != ErrorTooLarge || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "everyone") {
			t.Fatalf("%d recipients: %v", len(to), err)
		}
		to = append(to, r.to("bob")...)
	}
	next := r.send("alice", Draft{To: r.to("bob")})
	if f := r.record(next).Record.Fields(); f.Prev != first || f.Seq != 2 || !slices.Equal(f.To, r.to("bob")) {
		t.Fatalf("unexpected next record: %+v", f)
	}
}

// Include the database read and late flags, without writing receipts.
func BenchmarkRestartInbox(b *testing.B) {
	for _, n := range []int{16, 64, 128} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r, _ := restartChain(b, n)
			b.ReportAllocs()
			for b.Loop() {
				page, err := r.m.Inbox(b.Context(), mRoom, "bob")
				if err != nil || len(page.Entries) != 2*n {
					b.Fatalf("got %d messages, want %d: %v", len(page.Entries), 2*n, err)
				}
				for _, e := range page.Entries {
					if e.Late {
						b.Fatalf("linked record %s was late", e.ID)
					}
				}
			}
		})
	}
}

// The store asks for one starting position per held stream in a single
// transaction. Each stream in this chain is covered by the last head.
func BenchmarkRestartFrontier(b *testing.B) {
	r, tip := restartChain(b, 128)
	rooms := &Rooms{m: r.m}
	from := map[string][]string{r.m.ID: {tip.ID}}
	var streams []store.Stream
	if err := r.st.View(b.Context(), func(rd *store.Reader) error {
		var err error
		streams, err = rd.Streams(mRoom)
		return err
	}); err != nil || len(streams) != 128 {
		b.Fatal(len(streams), err)
	}
	b.ReportAllocs()
	for b.Loop() {
		err := r.st.View(b.Context(), func(rd *store.Reader) error {
			a := rooms.access(rd, mRoom, members.Permission{All: true}, from)
			for _, s := range streams {
				n, err := a.Frontier(s)
				if err != nil {
					return err
				}
				if n != s.Contig {
					return fmt.Errorf("got %d for %s, want %d", n, s.Epoch, s.Contig)
				}
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// Two branches share a prefix. A message on either branch is late
// relative to the other until a new stream follows both.
func TestLateAcrossBranchesAndOutOfOrderConfirmations(t *testing.T) {
	r, tail := restartChain(t, 1)
	start := r.record(tail.ID).Record.Fields().Prev
	put := func(epoch int, links ...core.Link) core.Link {
		r.tick()
		id := fmt.Sprintf("%016x", epoch)
		rec := r.putOwn(core.RecordFields{Epoch: id, Kind: core.KindMessage, Agent: "alice", Text: "update", Links: links})
		return core.Link{Epoch: id, Seq: 1, ID: rec.ID()}
	}
	left := put(2, core.Link{Epoch: tail.Epoch, Seq: 1, ID: start})
	right := put(3, tail)
	join := put(4, left, right)
	check := func(want ...bool) []Entry {
		t.Helper()
		page := r.inbox("bob")
		if len(page) != len(want) {
			t.Fatalf("got %d entries, want %d", len(page), len(want))
		}
		for i, e := range page {
			if e.Late != want[i] {
				t.Fatalf("entry %d (%s) late=%v, want %v", i, e.ID, e.Late, want[i])
			}
		}
		return page
	}
	page := check(false, false, true, true, false)
	r.seen("bob", page[4:])
	older := check(true, true, true, true)
	r.seen("bob", older)
	// Confirming ancestors must not move the recorded head backwards.
	put(5, left, right)
	put(6, join)
	check(true, true)

	// A repeated confirmation must not duplicate the stored head.
	if err := r.m.view(t.Context(), mRoom, func(v *roomView) error {
		h, err := v.get(join.ID)
		if err != nil {
			return err
		}
		heads := map[string][]string{h.author: {join.ID}}
		late, err := v.addHead(heads, h)
		if err != nil || !late || !slices.Equal(heads[h.author], []string{join.ID}) {
			t.Fatalf("repeat confirmation: heads %v, late %v, error %v", heads, late, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A direct link to an early position and a longer path to a later
// position must agree with the admission frontier, in either head order.
func TestFrontierCombinesPathsOnlyForCompleteAuthors(t *testing.T) {
	r, tail := restartChain(t, 3)
	start := r.record(tail.ID).Record.Fields().Prev
	early := core.Link{Epoch: tail.Epoch, Seq: 1, ID: start}
	next := r.putOwn(core.RecordFields{Epoch: "00000000000000a1", Kind: core.KindMessage, Agent: "alice", Text: "next", Links: []core.Link{tail}})
	last := r.putOwn(core.RecordFields{Epoch: "00000000000000a2", Kind: core.KindMessage, Agent: "alice", Text: "last", Links: []core.Link{early, {Epoch: next.Fields().Epoch, Seq: 1, ID: next.ID()}}})
	peer := newTestKey()
	other := r.put(peer, core.RecordFields{Epoch: tail.Epoch, Kind: core.KindMessage, Agent: "eve", Text: "other"})
	rooms := &Rooms{m: r.m}
	err := r.st.View(t.Context(), func(rd *store.Reader) error {
		for _, tc := range []struct {
			heads []string
			want  int64
		}{
			{[]string{start, last.ID()}, 2},
			{[]string{last.ID(), start}, 2},
			{[]string{start}, 1},
			{[]string{start, tail.ID}, 2},
			{nil, 0},
			{[]string{last.ID(), strings.Repeat("0", core.IDHexLen)}, 0},
			{[]string{last.ID(), other.ID()}, 0},
		} {
			from := map[string][]string{r.m.ID: tc.heads, peer.NodeID(): {other.ID()}}
			a := rooms.access(rd, mRoom, members.Permission{All: true}, from)
			for _, author := range []string{r.m.ID, peer.NodeID(), r.m.ID} {
				want := tc.want
				if author != r.m.ID {
					want = 1
				}
				got, err := a.Frontier(store.Stream{Author: author, Epoch: tail.Epoch, Contig: 2})
				if err != nil || got != want {
					t.Fatalf("heads %v author %s: got %d, want %d, %v", tc.heads, author, got, want, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
