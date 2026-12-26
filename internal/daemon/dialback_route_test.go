package daemon

import (
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/peer"
)

// A member may ask a daemon to call back an address, to learn whether it is
// reachable. The daemon answers, and never calls an address of its own computer.
func TestARunningDaemonAnswersAMembersDialBackAndCallsNoAddressOfItsOwnComputer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newMachine(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	join(t, a, b, room, localapi.InviteReq{}, false)

	bait, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bait.Close()
	var called atomic.Int32
	go func() {
		for {
			c, err := bait.Accept()
			if err != nil {
				return
			}
			called.Add(1)
			c.Close()
		}
	}()

	id, err := peer.LoadIdentity(b.home)
	if err != nil {
		t.Fatal(err)
	}
	book := addrbook.NewBook()
	book.Learn(a.node, []string{a.ln.ln.Addr().String()}, time.Now())
	addr := bait.Addr().String()
	got, err := peer.NewPullClient(id, book).DialBack(t.Context(), a.node, []string{addr})
	if err != nil {
		t.Fatalf("a member asks: %v", err)
	}
	if !slices.Equal(got.NotTried, []string{addr}) || len(got.Reached) != 0 || got.Saw != "127.0.0.1" {
		t.Errorf("answer: %+v", got)
	}
	if n := called.Load(); n != 0 {
		t.Errorf("the daemon called the loopback address %d times", n)
	}
}
