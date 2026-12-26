package daemon

import (
	"context"
	"log/slog"
	"slices"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
)

// remoteSide is Remote Control as the rest of the daemon gives it to the link.
type remoteSide struct {
	serve   remote.Serve    // answers other computers; it is never given the Link, so control ends here (one hop)
	granted func() []string // the computers with a permission now
	changed <-chan struct{} // granted has other computers now
	link    func(remote.Link)
}

// newRemoteSide lets in the computers with a grant (D230).
func newRemoteSide(s *node.Surface, board *prompts.Board, version string, changed <-chan struct{}) remoteSide {
	return remoteSide{serve: remote.NewServe(localapi.RemoteHost(s, version, board)), changed: changed,
		granted: func() []string {
			ids, err := s.Grants().Computers(context.Background())
			if err != nil {
				slog.Error("remote control: reading the permissions", "err", err)
			}
			return ids
		},
		link: func(remote.Link) {},
	}
}

// newControl connects side to the network: the route and the calls out are the
// Control, and run keeps the links to the computers that may control this one.
func newControl(id *peer.Identity, book *addrbook.Book, rooms *node.Rooms, g *gate, usable func(string) bool, side remoteSide) (ctl *peer.Control, run func(context.Context, <-chan struct{})) {
	ctl = peer.NewControl(id, book, peer.ControlOpts{Member: rooms.SharesRoom, Usable: usable,
		Serve: func(ctx context.Context, from string, q remote.Request) remote.Reply {
			if !g.enter() {
				return remote.Reply{Code: remote.CodeFailed, Error: errStopping.Error()}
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

// newBoard makes the Board of the permission prompts. Its sources are watched
// only while the page here is used or another computer may answer (D234).
func newBoard(ctx context.Context, s *node.Surface, sources ...prompts.Source) *prompts.Board {
	return prompts.NewBoard(func() bool {
		ok, err := s.Grants().SomebodyMay(ctx, remote.Approve)
		if err != nil && ctx.Err() == nil {
			slog.Error("remote control: reading the permissions", "err", err)
		}
		return ok
	}, sources...)
}

// signal says that something changed to whoever looks next, and does not wait.
func signal(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
