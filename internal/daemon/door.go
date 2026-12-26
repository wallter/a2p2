package daemon

import (
	"context"
	"net"

	"github.com/wallter/a2p2/internal/door"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
)

// doorMaxConns is apart from those of the page and of other computers.
const doorMaxConns = 32

// newDoor makes the door for a phone, closed until its Open (D233).
func (r *run) newDoor(ctx context.Context, s *node.Surface, board *prompts.Board, others *remote.Computers, g *gate) *door.Door {
	listen := func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
	if r.o.DoorListen != nil {
		listen = r.o.DoorListen
	}
	return door.New(ctx, door.Opts{
		Self: s.MachineID(), Grants: s.Grants(), Wrap: g.wrap,
		Remote: remote.NewDoor(localapi.RemoteHost(s, r.version, board), remote.Known{ID: s.MachineID(), Name: r.cfg.Name}, others),
		Listen: func(addr string) (net.Listener, error) {
			ln, err := listen(addr)
			if err != nil {
				return nil, err
			}
			return newConnLimitListener(ln, doorMaxConns), nil
		},
	})
}
