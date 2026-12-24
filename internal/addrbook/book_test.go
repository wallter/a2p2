package addrbook

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

var wNode = strings.Repeat("c", 64)

var bookT0 = time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)

func addrsN(prefix string, n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("%s%d:7443", prefix, i))
	}
	return out
}

func TestALinkURLTakesNoPlaceOfAPeersAddresses(t *testing.T) {
	t.Parallel()
	b := NewBook()
	b.Learn(wNode, append(addrsN("self", 6), "https://a2p2.example/l", "http://a2p2.example/m"), bookT0)
	b.Learn(wNode, []string{"ninth:7443"}, bookT0)
	got := b.Addrs(wNode)
	if len(got) != 7 || !slices.Contains(got, "ninth:7443") || slices.ContainsFunc(got, func(a string) bool { return strings.Contains(a, "://") }) {
		t.Fatalf("%v", got)
	}
}

func TestAnAddressANodeGivesForItselfTakesASlotBeforeOneHeardFromAThirdParty(t *testing.T) {
	t.Parallel()
	b := NewBook()
	b.Learn(wNode, addrsN("gossip", 8), bookT0)
	b.Replace(wNode, []string{"self:7443"}, bookT0)
	got := b.Addrs(wNode)
	if len(got) != wire.MaxAddrs || got[0] != "self:7443" {
		t.Fatalf("after its own word: %v", got)
	}
	b.Learn(wNode, addrsN("more", 8), bookT0)
	if got := b.Addrs(wNode); !slices.Contains(got, "self:7443") || len(got) != wire.MaxAddrs {
		t.Fatalf("gossip pushed out its own address: %v", got)
	}
}

func TestAFailingAddressGoesLastAndIsDroppedAfterADayAndFiveAttempts(t *testing.T) {
	t.Parallel()
	b := NewBook()
	b.Replace(wNode, []string{"one:1", "two:2"}, bookT0)
	b.Failed(wNode, "one:1", bookT0)
	if got := b.Addrs(wNode); got[0] != "two:2" {
		t.Fatalf("after one failure: %v", got)
	}
	b.Worked(wNode, "one:1")
	if got := b.Dial(wNode); got[0].Addr != "one:1" || !got[0].Good {
		t.Fatalf("after it worked: %+v", got)
	}
	for i := 0; i < 4; i++ {
		b.Failed(wNode, "two:2", bookT0.Add(time.Duration(i)*time.Hour*12))
	}
	if !slices.Contains(b.Addrs(wNode), "two:2") {
		t.Fatal("dropped before five attempts")
	}
	b.Failed(wNode, "two:2", bookT0.Add(25*time.Hour))
	if slices.Contains(b.Addrs(wNode), "two:2") {
		t.Fatalf("kept after a day and five attempts: %v", b.Addrs(wNode))
	}
}

func TestAddressesOfMembersSurviveARestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a2p2.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	stranger := wNode[:63] + "d"
	b.Replace(wNode, []string{"self:1"}, bookT0)
	b.Learn(wNode, []string{"gossip:2"}, bookT0)
	b.Learn(stranger, []string{"x:3"}, bookT0)
	b.Worked(wNode, "gossip:2")
	st.Close()
	if st, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err = LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b.Keep(func(n string) bool { return n == wNode })
	if got := b.Dial(wNode); len(got) != 2 || got[0].Addr != "gossip:2" || !got[0].Good {
		t.Fatalf("after a restart: %+v", got)
	}
	if b.Addrs(stranger) != nil {
		t.Fatal("kept an address of a node in no room here")
	}
	rows, _ := st.PeerAddrs(ctx)
	for _, r := range rows {
		if r.Node == stranger {
			t.Fatal("the non-member's address is still stored")
		}
	}
}

func TestAMachinesOwnNewListReplacesItsOldOneAndAnEmptyListChangesNothing(t *testing.T) {
	t.Parallel()
	b := NewBook()
	b.Replace("n", []string{"198.51.100.7:40001", "192.168.1.5:7423"}, bookT0)
	b.Learn("n", []string{"10.0.0.5:7423"}, bookT0)
	b.Replace("n", []string{"192.168.1.5:7423"}, bookT0.Add(time.Hour))
	got := b.Addrs("n")
	if slices.Contains(got, "198.51.100.7:40001") || !slices.Contains(got, "192.168.1.5:7423") || !slices.Contains(got, "10.0.0.5:7423") {
		t.Fatalf("after its new list: %v", got)
	}
	b.Replace("n", nil, bookT0.Add(2*time.Hour))
	if after := b.Addrs("n"); !slices.Equal(after, got) {
		t.Fatalf("an empty list changed %v to %v", got, after)
	}
}

func TestDelayedRemovalPreservesReadmittedAddress(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "book.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err := LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	b.Learn(wNode, []string{"old:1"}, bookT0)

	gone := b.RemoveNonmembers(func(string) bool { return false })
	if len(gone) != 1 {
		t.Fatal(gone)
	}
	b.Learn(wNode, []string{"new:2"}, bookT0)
	b.SaveRemoved(gone)
	reloaded, err := LoadBook(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Addrs(wNode); !slices.Equal(got, []string{"new:2"}) {
		t.Fatalf("stored %v", got)
	}
}

func TestTheNoteOfAnotherVersionEndsWithAGoodPullOrTheMembership(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "book.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	b, err := LoadBook(t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	b.OtherVersion(wNode)
	b.Keep(func(string) bool { return true })
	if !b.HasOtherVersion(wNode) {
		t.Fatal("the note of a member is gone")
	}
	b.Keep(func(string) bool { return false })
	if b.HasOtherVersion(wNode) {
		t.Fatal("the note of a machine that is no member stays")
	}
	b.OtherVersion(wNode)
	b.SameVersion(wNode)
	if b.HasOtherVersion(wNode) {
		t.Fatal("the note stays after a good pull")
	}
}
