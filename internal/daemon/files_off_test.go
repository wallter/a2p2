package daemon

import (
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// With networking turned off, a fetch dials nobody, though the author is a
// member whose address is known and that listens; the file is asked for
// again, and arrives, once networking is on.
//
// Requirements: L1
func TestAFetchWithNetworkingOffDialsNobodyAndTheFileComesWhenItIsOnAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newMachine(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	data := "asked for while off\n"
	msg, sha := sendFile(t, a, ann, room, "notes.txt", data)
	within(t, fileDeadline, "the file list", func() bool {
		for _, e := range call[localapi.Entries](b, "history", localapi.HistoryReq{Room: room, Agent: bea}).Entries {
			if e.ID == msg && !e.FilesPending && len(e.Files) == 1 {
				return true
			}
		}
		return false
	})
	b.setNet(node.NetworkOff)
	time.Sleep(200 * time.Millisecond) // a's own calls in progress when b stopped listening end
	before := a.ln.accepted.Load()
	r := call[localapi.FetchResp](b, "fetch", localapi.FetchReq{Agent: bea, Room: room, SHA384: sha, WaitMS: 1500})
	if r.State != node.FetchComing {
		t.Fatalf("fetch while off = %+v", r)
	}
	if n := a.ln.accepted.Load() - before; n != 0 {
		t.Fatalf("%d connections to the author while networking was off", n)
	}
	b.setNet(node.NetworkOn)
	// by the want alone: another fetch would start the download itself
	within(t, 90*time.Second, "the wanted file", func() bool {
		for _, e := range call[localapi.Entries](b, "history", localapi.HistoryReq{Room: room, Agent: bea}).Entries {
			if e.ID == msg && len(e.Files) == 1 && e.Files[0].State == node.FileStateHere {
				return true
			}
		}
		return false
	})
	listArrives(t, b, bea, room, msg, sha, data)
}
