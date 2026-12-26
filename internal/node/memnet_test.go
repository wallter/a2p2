package node

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type memNet struct {
	mu        sync.Mutex
	nodes     map[string]*Exchange
	down      map[string]bool
	noInbound map[string]bool

	lose func(from, to string, req *wire.PullRequest, resp *wire.PullResponse) bool

	tamper func(from, to string, resp *wire.PullResponse)

	tamperReq func(from, to string, q *wire.PullRequest)

	reqBytes, respBytes []int
	heard               []*wire.PullRequest

	pageText, offerText []string
}

var errUnreachable = &wire.TransportError{Err: errors.New("peer unreachable")}
var errLost = errors.New("response lost")

func newMemNet() *memNet {
	return &memNet{nodes: map[string]*Exchange{}, down: map[string]bool{}, noInbound: map[string]bool{}}
}

func (n *memNet) attach(id string, x *Exchange) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.nodes[id] = x
}

func (n *memNet) link(from string) wire.PullTransport { return memLink{n, from} }

type memLink struct {
	net  *memNet
	from string
}

func (l memLink) Pull(ctx context.Context, peer string, req *wire.PullRequest) (*wire.PullResponse, error) {
	n := l.net
	n.mu.Lock()
	x := n.nodes[peer]
	unreachable := x == nil || n.down[peer] || n.down[l.from] || n.noInbound[peer]
	n.mu.Unlock()
	if unreachable {
		return nil, errUnreachable
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	n.reqBytes = append(n.reqBytes, len(b))
	n.mu.Unlock()
	if len(b) > maxRequestBytes {
		return nil, wire.Refuse(413, wire.CodeTooLarge, "")
	}

	qp, perr := wire.DecodePullRequest(b)
	if perr != nil {
		return nil, perr
	}
	q := *qp
	n.mu.Lock()
	tamperReq := n.tamperReq
	n.mu.Unlock()
	if tamperReq != nil {
		tamperReq(l.from, peer, &q)
	}
	n.mu.Lock()
	n.heard = append(n.heard, &q)
	n.offerText = append(n.offerText, withText(q.Offer)...)
	n.mu.Unlock()
	n.mu.Lock()
	if from := n.nodes[l.from]; from != nil {
		q.Date = from.r.m.now()
	}
	n.mu.Unlock()
	resp, err := x.Serve(ctx, l.from, &q)
	if err != nil {
		var pe *wire.PullError
		if errors.As(err, &pe) {
			c := *pe
			return nil, &c
		}
		return nil, err
	}
	rb, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	n.respBytes = append(n.respBytes, len(rb))
	n.pageText = append(n.pageText, withText(resp.Page)...)
	lose, tamper := n.lose, n.tamper
	n.mu.Unlock()
	op, err := wire.DecodePullResponse(rb)
	if err != nil {
		return nil, err
	}
	out := *op
	out.Date = x.r.m.now()
	if lose != nil && lose(l.from, peer, &q, &out) {
		return nil, errLost
	}
	if tamper != nil {
		tamper(l.from, peer, &out)
	}
	return &out, nil
}

func withText(wires []json.RawMessage) []string {
	var out []string
	for _, w := range wires {
		if r, err := core.ParseRecord(w); err == nil && len(r.Body()) > 0 {
			out = append(out, r.ID())
		}
	}
	return out
}
