// Package remote is Remote Control: what a person may do on this computer from
// another computer of theirs, and who may do it. It knows nothing about HTTP,
// TLS or SQL.
package remote

import (
	"context"
	"encoding/json"
	"errors"
)

// Request is one remote operation, as it comes from outside.
type Request struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
	Key  string          `json:"key,omitempty"` // of a write: the same key again gives the same result
}

// Reply is the answer to a Request.
type Reply struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"` // for a person
	Code   string          `json:"code,omitempty"`  // not_allowed, unknown_op, bad_request, too_big, failed
}

// Serve answers a request of another computer. from is its full id, proved by the connection, never read from the request.
type Serve func(ctx context.Context, from string, q Request) Reply

// Link calls another computer. The error is one of ErrUnreachable, ErrSlow, ErrTooOld, ErrBusy; "not allowed" is a Reply.
type Link interface {
	Call(ctx context.Context, computer string, q Request) (Reply, error)
}

// The errors of a Link.
var (
	ErrUnreachable = errors.New("the other computer cannot be reached")
	ErrSlow        = errors.New("the other computer answers too slowly") // it began to answer: it is there
	ErrTooOld      = errors.New("the other computer needs a newer a2p2")
	ErrBusy        = errors.New("the other computer is busy")
)
