package mcpshim

// fetch: the state of one file of a message, and its bytes when they
// are here.

import (
	"context"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// fetch is inbox with fetch: the state of one file and, when it is here,
// the path of a verified copy. It never returns the file's bytes.
func (sh *shim) fetch(ctx context.Context, room, sha string, wait int) (string, error) {
	var r localapi.FetchResp
	err := sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "fetch", localapi.FetchReq{Agent: agent, Room: room, SHA384: sha, WaitMS: int64(wait) * 1000}, &r)
	})
	if err != nil {
		return "", err
	}
	type holder struct {
		Machine string `json:"machine"`
		At      string `json:"at"`
		Answer  string `json:"answer"`
	}
	type out struct {
		State   string   `json:"state"`
		Path    string   `json:"path,omitempty"`
		Name    string   `json:"name,omitempty"`
		Message string   `json:"message,omitempty"`
		Size    int64    `json:"size"`
		Have    int64    `json:"have,omitempty"`
		From    string   `json:"from,omitempty"`
		Reason  string   `json:"reason,omitempty"`
		Holders []holder `json:"holders,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	var shared map[string]bool
	if st, err := sh.status(ctx); err == nil {
		shared = sharedOf(st)
	}
	o := out{State: r.State, Path: r.Path, Name: line(r.Name, 0), Message: r.Message, Size: r.Size, Have: r.Have,
		From: machineID(r.From, shared[r.From]), Reason: r.Reason}
	if r.From == "" {
		o.From = ""
	}
	for i, h := range r.Holders {
		if i >= maxListed {
			break
		}
		o.Holders = append(o.Holders, holder{machineID(h.Node, shared[h.Node]), h.At, h.Answer})
	}
	switch r.State {
	case node.FetchHere:
		o.Note = noteFetched
	case node.FetchFetching:
		o.Note = noteFetching
	case node.FetchComing:
		o.Note = noteComing
	}
	return jsonOut(o)
}
