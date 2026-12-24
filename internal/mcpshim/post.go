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
	callerKey := req.ClientRef != ""
	if len(req.Files) == 0 && !callerKey {
		req.ClientRef = rand.Text()
	}
	var result localapi.SendResp
	if callerKey && len(req.Files) != 0 {
		return result, inputError("client_ref cannot be combined with files")
	}
	var uncertain bool
	err := sh.call(ctx, func(agent string) error {
		if uncertain && agent != req.Agent {

			return uncertainSend(callerKey)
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
			return uncertainSend(callerKey)
		}
		return err
	})
	if err != nil && uncertain {
		return result, uncertainSend(callerKey)
	}
	return result, err
}

func uncertainSend(callerKey bool) error {
	msg := "The send may have succeeded. Check recent messages and any pending file request before sending again."
	if callerKey {
		msg = "The send may have succeeded. Retry the identical send with the same client_ref, agent and a2p2 home within 30 days of the first attempt."
	}
	return &localapi.Error{User: true, Code: node.ErrorSendUncertain, Msg: msg}
}
