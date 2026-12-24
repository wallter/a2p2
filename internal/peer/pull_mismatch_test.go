package peer

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
)

func TestAPullRefusedForAForeignCertificateRecordsTheAddressAndItsClaimedIssuer(t *testing.T) {
	t.Parallel()
	in := startInspector(t, "Example Corp Inspection CA", true)
	y := newID(t)
	good := serve(t, y, &countH{}, nil)
	book := addrbook.NewBook()
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	book.Replace(y.NodeID(), []string{in.addr}, time.Now())
	if _, err := cl.Pull(bg, y.NodeID(), opening()); err == nil {
		t.Fatal("pulled through a foreign certificate")
	}
	got := book.Mismatches(y.NodeID(), time.Now(), node.QuietAfter)
	if len(got) != 1 || got[0].Addr != in.addr || got[0].Issuer != "Example Corp Inspection CA" {
		t.Fatalf("%+v", got)
	}
	if got[0].Kind != addrbook.MismatchForeign {
		t.Fatalf("kind %q", got[0].Kind)
	}
	book.Learn(y.NodeID(), []string{good}, time.Now())
	if _, err := cl.Pull(bg, y.NodeID(), opening()); err != nil {
		t.Fatalf("the good address did not carry the pull: %v", err)
	}
	got = book.Mismatches(y.NodeID(), time.Now(), node.QuietAfter)
	if len(got) != 1 || got[0].Addr != in.addr {
		t.Fatalf("the bad address must remain the only mismatch: %+v", got)
	}
}

func TestAPullThatMeetsAnotherA2p2MachineRecordsItWithoutAnIssuer(t *testing.T) {
	t.Parallel()
	other := newID(t)
	addr := serve(t, other, &countH{}, nil)
	want := newID(t).NodeID()
	book := addrbook.NewBook()
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	book.Replace(want, []string{addr}, time.Now())
	if _, err := cl.Pull(bg, want, opening()); err == nil {
		t.Fatal("pulled from another machine")
	}
	got := book.Mismatches(want, time.Now(), node.QuietAfter)
	if len(got) != 1 || got[0].Addr != addr || got[0].Kind != addrbook.MismatchOtherMachine || got[0].Issuer != "" {
		t.Fatalf("%+v", got)
	}
}

func TestAPullThatWorksForgetsTheMismatchOfThatAddress(t *testing.T) {
	t.Parallel()
	y := newID(t)
	good := serve(t, y, &countH{}, nil)
	book := addrbook.NewBook()
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	book.Replace(y.NodeID(), []string{good}, time.Now())
	book.Mismatch(y.NodeID(), good, addrbook.MismatchForeign, "Old CA", time.Now())
	if _, err := cl.Pull(bg, y.NodeID(), opening()); err != nil {
		t.Fatal(err)
	}
	if got := book.Mismatches(y.NodeID(), time.Now(), node.QuietAfter); len(got) != 0 {
		t.Fatalf("kept after the address worked: %+v", got)
	}
}
