package daemon

// peerHandler: the peer routes /p/v3/join and /p/v3/pull, and the link
// server's lookups and connections around them.

import (
	"context"
	"net/http"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// peerHandler serves the peer routes, /p/v3/join and /p/v3/pull, each
// call inside the gate.
type peerHandler struct {
	*node.JoinServer
	rooms *node.Rooms
	x     *node.Exchange
	g     *gate
	db    *node.DialBackServer
	reach *node.Reacher
}

// SharesRoom tells the listener which keys are members, so that keys that
// share no room here get only their own small share of its connection
// slots (peer.MemberHandler).
func (h peerHandler) SharesRoom(n string) bool { return h.rooms.SharesRoom(n) }

// Inbound records a connection in for "reachable by peers" (DESIGN 11).
func (h peerHandler) Inbound(from, local string) {
	if h.reach != nil {
		h.reach.ConnectedIn(from, local)
	}
}

func (h peerHandler) MayAsk(from string) *node.PullError { return h.db.MayAsk(from) }

func (h peerHandler) DialBack(ctx context.Context, from, source string, q *node.DialBackRequest) (*node.DialBackResponse, *node.PullError) {
	if !h.g.enter() {
		return nil, &node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable, RetryAfter: time.Second}
	}
	defer h.g.leave()
	return h.db.DialBack(ctx, from, source, q)
}

func (h peerHandler) Serve(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error) {
	if !h.g.enter() {
		return nil, errStopping
	}
	defer h.g.leave()
	return h.x.Serve(ctx, from, q)
}

func (h peerHandler) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply {
	if !h.g.enter() {
		return node.JoinReply{Status: http.StatusServiceUnavailable, RetryAfter: node.JoinRetry}
	}
	defer h.g.leave()
	return h.JoinServer.Handle(ctx, key, source, body)
}
