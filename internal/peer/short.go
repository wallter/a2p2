package peer

// POST /p/v3/short (PROTOCOL 5.4): a short invite code resolved to its
// long token, on the pinned listener only. Like /p/v3/join it is reached
// by keys the server has not pinned, since a joiner is not a member yet:
// the same source limits apply before and after the bounded body is
// read, and the node is handed the key the TLS session proof showed. A
// machine whose handler does not offer the route answers the mux's plain
// 404, with no a2p2 error body, which the joiner reads as "unsupported".
// The route is not offered on the inspectable link (PROTOCOL 11): the
// code and its answer would be readable there.

import (
	"context"
	"net/http"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

const pathShortV3 = "/p/v3/short"

// ShortHandler resolves short codes (node.JoinServer.HandleShort). key
// is the composite key the requester's TLS session proof showed, nil if
// none. Optional: without it the listener has no /p/v3/short.
type ShortHandler interface {
	HandleShort(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply
}

// shortV3Route serves /p/v3/short with the join exchange's source limits,
// counted apart from the join route's; every resolve is charged as an
// open, and a body over node.MaxShortRequestSize is refused unread.
func shortV3Route(h ShortHandler) http.Handler {
	return strangerRoute(h.HandleShort, node.MaxShortRequestSize, func([]byte) bool { return false })
}

// Resolve sends a resolve to the first of addrs that answers, as Join
// does: the server's key is checked inside the handshake before any byte
// of body is written. The answer is returned as received; a 404 without
// a JSON error body is a machine without the route.
func (c *JoinClient) Resolve(ctx context.Context, addrs []string, check func(string) error, body []byte) (node.JoinReply, error) {
	return c.post(ctx, pathShortV3, addrs, check, body)
}
