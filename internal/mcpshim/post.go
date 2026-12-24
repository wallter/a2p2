package mcpshim

import (
	"context"
	"crypto/rand"
	"errors"
	"net"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// post sends once, and again only when the daemon can tell that it is the
// same send.
func (sh *shim) post(ctx context.Context, req localapi.SendReq) (localapi.SendResp, error) {
	if len(req.Files) == 0 {
		req.ClientRef = rand.Text()
	}
	var result localapi.SendResp
	var uncertain bool
	err := sh.call(ctx, func(agent string) error {
		if uncertain && agent != req.Agent {
			return errSendUncertain
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		req.Agent = agent
		var answer localapi.SendResp
		err := sh.c.Call(ctx, "send", req, &answer)
		if err == nil {
			result = answer
			return nil
		}
		var e *localapi.Error
		if errors.As(err, &e) && e.User {
			return err
		}
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return err
		}
		uncertain = true
		if len(req.Files) != 0 {
			return errSendUncertain
		}
		return err
	})
	if err != nil && uncertain {
		return result, errSendUncertain
	}
	return result, err
}

var errSendUncertain = &localapi.Error{User: true, Code: node.ErrorSendUncertain,
	Msg: "The send may have succeeded. Check recent messages and any pending file request before sending again."}
