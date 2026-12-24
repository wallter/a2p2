package daemon

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/remote"
)

// remoteSide is Remote Control as the rest of the daemon gives it to the link.
type remoteSide struct {
	serve   remote.Serve    // answers other computers; it is never given the Link, so control ends here (one hop)
	granted func() []string // the computers with a permission now
	changed <-chan struct{} // granted has other computers now
	link    func(remote.Link)
}

// newRemoteSide lets nobody in: the permissions are not joined yet.
func newRemoteSide() remoteSide {
	return remoteSide{
		serve: func(context.Context, string, remote.Request) remote.Reply {
			return remote.Reply{Code: "not_allowed", Error: "this computer allows no remote control"}
		},
		granted: func() []string { return nil },
		link:    func(remote.Link) {},
	}
}

// newControl connects side to the network: the route and the calls out are the
// Control, and run keeps the links to the computers that may control this one.
func newControl(id *peer.Identity, book *addrbook.Book, rooms *node.Rooms, g *gate, usable func(string) bool, side remoteSide) (ctl *peer.Control, run func(context.Context, <-chan struct{})) {
	ctl = peer.NewControl(id, book, peer.ControlOpts{Member: rooms.SharesRoom, Usable: usable,
		Serve: func(ctx context.Context, from string, q remote.Request) remote.Reply {
			if !g.enter() {
				return remote.Reply{Code: "failed", Error: errStopping.Error()}
			}
			defer g.leave()
			return side.serve(ctx, from, q)
		}})
	side.link(ctl)
	return ctl, func(ctx context.Context, netChanged <-chan struct{}) {
		defer ctl.Close()
		remote.Keeper{Hold: ctl.Hold, Changed: side.changed, NetChanged: netChanged, Granted: func() []string {
			return slices.DeleteFunc(slices.Clone(side.granted()), func(c string) bool { return !rooms.SharesRoom(c) })
		}}.Run(ctx)
	}
}
