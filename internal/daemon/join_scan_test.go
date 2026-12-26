package daemon

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// The other joins of this package ask a second time and do not wait. This one
// gives no further command: only the daemon's own scan can finish it.
func TestARunningDaemonEntersARoomConfirmedLaterWithoutAnotherCommand(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newMachine(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	tok := call[localapi.InviteResp](a, "room/invite", localapi.InviteReq{Room: room}).Token
	pv := call[localapi.PreviewResp](b, "room/join", localapi.JoinReq{Token: tok})
	call[localapi.AcceptResp](b, "room/join/accept", localapi.AcceptReq{Token: tok, Preview: pv.Preview})
	q := call[localapi.RequestsResp](a, "requests", localapi.Empty{}).Requests[0]
	call[localapi.ConfirmResp](a, "confirm", localapi.ConfirmReq{ID: q.ID, Text: q.Text, Approve: true})
	surfacetest.Eventually(t, 60*time.Second, "the daemon to enter the room", func() bool {
		var rl localapi.RoomsResp
		err := b.c.Call(context.Background(), "room/list", localapi.RoomListReq{Room: room}, &rl)
		return err == nil && len(rl.Rooms) == 1 && slices.ContainsFunc(rl.Rooms[0].Members, func(m localapi.Member) bool { return m.Node == b.node })
	})
}
