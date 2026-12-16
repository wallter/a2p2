package node

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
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
