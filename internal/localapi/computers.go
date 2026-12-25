package localapi

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
)

type (
	// Computer is another computer and whether it can be controlled from here.
	// name is as that computer wrote it, why is escaped.
	Computer struct {
		ID    string         `json:"id"`
		Name  string         `json:"name,omitempty"`
		State string         `json:"state"`
		Why   string         `json:"why,omitempty"`
		May   []remote.Right `json:"may,omitempty"`
		Since string         `json:"since,omitempty"`
	}
	ComputersReq struct {
		Again bool `json:"again,omitempty"` // do not trust an answer older than a few seconds
		// Named asks which one computer a person means (remote.Computers.Find): only its
		// id and name are given, and it is not asked anything.
		Named string `json:"named,omitempty"`
	}
	ComputersResp struct {
		Computers []Computer `json:"computers"`
	}

	// RemoteAskReq is one operation of remote.Ops on another computer, which a
	// person at a terminal names (remote.Computers.Find). The response is that computer's.
	RemoteAskReq struct {
		Computer string          `json:"computer"`
		Op       string          `json:"op"`
		Args     json.RawMessage `json:"args,omitempty"`
		Key      string          `json:"key,omitempty"` // of a write
	}
)

// ComputersOf writes the list for the page and the command line.
func ComputersOf(cs []remote.Computer) ComputersResp {
	out := ComputersResp{Computers: make([]Computer, 0, len(cs))}
	for _, c := range cs {
		o := Computer{ID: c.ID, Name: c.Name, State: c.State, Why: c.Why, May: c.May}
		if !c.Since.IsZero() {
			o.Since = Time(c.Since)
		}
		out.Computers = append(out.Computers, o)
	}
	return out
}

func computerRoutes(calls CallTable, others *remote.Computers) {
	handle(calls, "remote/list", func(ctx context.Context, r ComputersReq) (ComputersResp, error) {
		if r.Named != "" {
			k, err := others.Find(r.Named)
			if err != nil {
				return ComputersResp{}, otherError(err)
			}
			return ComputersResp{Computers: []Computer{{ID: k.ID, Name: k.Name}}}, nil
		}
		return ComputersOf(others.List(ctx, r.Again)), nil
	})
	handle(calls, "remote/ask", func(ctx context.Context, r RemoteAskReq) (json.RawMessage, error) {
		q := remote.Request{Op: r.Op, Args: r.Args}
		if r.Key != "" {
			q.Key = remote.WriteKey("command", r.Key)
		}
		var out json.RawMessage
		k, err := others.Find(r.Computer)
		if err == nil {
			out, err = others.Ask(ctx, k.ID, q)
		}
		return out, otherError(err)
	})
}

func otherError(err error) error {
	var no *remote.Refused
	if errors.As(err, &no) {
		return &node.UserError{Msg: no.Msg, Code: otherCodes[no.Code]}
	}
	return err
}

// otherCodes are the codes of the local API for those of another computer.
var otherCodes = map[string]string{
	remote.CodeNotAllowed: node.ErrorNotAllowed, remote.CodeBadRequest: node.ErrorInvalid, remote.CodeTooBig: node.ErrorTooLarge,
	remote.CodeUnknownOp: node.ErrorVersion, remote.StateTooOld: node.ErrorVersion,
	remote.StateUnreachable: node.ErrorUnavailable, remote.CodeBusy: node.ErrorRateLimited, remote.CodeFailed: node.ErrorInternal,
}
