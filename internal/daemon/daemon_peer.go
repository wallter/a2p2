package daemon

import (
	"context"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/wire"
)

type peerHandler struct {
	*node.JoinServer
	rooms *node.Rooms
	x     *node.Exchange
	g     *gate
	db    *node.DialBackServer
	reach *node.Reacher
	ctl   *peer.Control
}

func (h peerHandler) Control() *peer.Control { return h.ctl }

func (h peerHandler) SharesRoom(n string) bool { return h.rooms.SharesRoom(n) }

func (h peerHandler) Inbound(from, local string) {
	if h.reach != nil {
		h.reach.ConnectedIn(from, local)
	}
}

func (h peerHandler) OtherVersion(from string) { h.x.OtherVersion(from) }

func (h peerHandler) MayAsk(from string) *wire.PullError { return h.db.MayAsk(from) }

func (h peerHandler) DialBack(ctx context.Context, from, source string, q *wire.DialBackRequest) (*wire.DialBackResponse, *wire.PullError) {
	if !h.g.enter() {
		return nil, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable, RetryAfter: time.Second}
	}
	defer h.g.leave()
	return h.db.DialBack(ctx, from, source, q)
}

func (h peerHandler) Serve(ctx context.Context, from string, q *wire.PullRequest) (*wire.PullResponse, error) {
	if !h.g.enter() {
		return nil, errStopping
	}
	defer h.g.leave()
	return h.x.Serve(ctx, from, q)
}

func (h peerHandler) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) wire.JoinReply {
	if !h.g.enter() {
		return wire.JoinReply{Status: http.StatusServiceUnavailable, RetryAfter: node.JoinRetry}
	}
	defer h.g.leave()
	return h.JoinServer.Handle(ctx, key, source, body)
}
