package peer

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestAPullRefusedForAForeignCertificateRecordsTheAddressAndItsClaimedIssuer(t *testing.T) {
	in := startInspector(t, "Example Corp Inspection CA", true)
	y := newID(t)
	good := serve(t, y, &countH{}, nil)
	book := node.NewAddrBook()
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	book.Replace(y.NodeID(), []string{in.addr}, time.Now())
	if _, err := cl.Pull(bg, y.NodeID(), opening()); err == nil {
		t.Fatal("pulled through a foreign certificate")
	}
	got := book.Mismatches(y.NodeID(), time.Now())
	if len(got) != 1 || got[0].Addr != in.addr || got[0].Issuer != "Example Corp Inspection CA" {
		t.Fatalf("%+v", got)
	}
	book.Learn(y.NodeID(), []string{good}, time.Now())
	_, _ = cl.Pull(bg, y.NodeID(), opening())
	for _, m := range book.Mismatches(y.NodeID(), time.Now()) {
		if m.Addr == good {
			t.Fatalf("the good address is marked: %+v", m)
		}
	}
}

func TestAPullThatWorksForgetsTheMismatchOfThatAddress(t *testing.T) {
	y := newID(t)
	good := serve(t, y, &countH{}, nil)
	book := node.NewAddrBook()
	cl := NewPullClient(newID(t), book)
	t.Cleanup(cl.Close)
	book.Replace(y.NodeID(), []string{good}, time.Now())
	book.Mismatch(y.NodeID(), good, "Old CA", time.Now())
	if _, err := cl.Pull(bg, y.NodeID(), opening()); err != nil {
		t.Fatal(err)
	}
	if got := book.Mismatches(y.NodeID(), time.Now()); len(got) != 0 {
		t.Fatalf("kept after the address worked: %+v", got)
	}
}
