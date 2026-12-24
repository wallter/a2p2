package web

import (
	"context"
	"net/http"
	"slices"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func (sv *server) seen(r *http.Request) (any, error) {
	var in struct {
		Room    string               `json:"room"`
		Entries []localapi.SeenEntry `json:"entries"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Entries) > node.MaxInboxLimit {
		return nil, &node.UserError{Msg: "too many entries"}
	}
	reads, want := make([]store.Read, 0, len(in.Entries)), map[string]string{}
	for _, e := range in.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
		want[e.Key] = e.Version
	}
	if _, err := sv.drawn(r.Context(), in.Room, func(e node.Entry) bool {
		v, ok := want[e.Key]
		return ok && v == e.Version
	}); err != nil {
		return nil, err
	}
	res, err := sv.s.Seen(r.Context(), sv.s.HumanID(), reads)
	out := []localapi.SeenResult{}
	for _, x := range res {
		out = append(out, localapi.SeenResult{Key: x.Key, OK: x.Confirmed})
	}
	return map[string]any{"results": out}, err
}

// drawn lists as shown to the person those entries of the page's inbox that
// match, and returns them.
func (sv *server) drawn(ctx context.Context, room string, match func(node.Entry) bool) ([]node.Entry, error) {
	in, err := sv.s.LookAtPage(ctx, &sv.looks, room)
	if err != nil {
		return nil, err
	}
	var es []node.Entry
	kept := map[string]bool{}
	for _, entries := range [][]node.Entry{in.Entries, in.Questions} {
		for _, e := range entries {
			if e.Kind != node.EntryRequest && !kept[e.Key] && match(e) {
				kept[e.Key] = true
				es = append(es, e)
			}
		}
	}
	return es, sv.s.Listed(ctx, sv.s.HumanID(), es)
}

// ack reports a question or reply handled and marks it read, in one call. The
// report comes first: if it fails, the message stays listed.
func (sv *server) ack(r *http.Request) (any, error) {
	var in struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	es, err := sv.drawn(r.Context(), "", func(e node.Entry) bool { return e.ID == in.ID && e.Version == in.Version })
	if err != nil {
		return nil, err
	}
	h, err := sv.s.Ack(r.Context(), sv.s.HumanID(), in.ID, in.Version)
	// A room-wide question with choices asks for no report: it is only marked read.
	if node.NotAddressed(err) && slices.ContainsFunc(es, func(e node.Entry) bool { return len(e.Choices) > 0 }) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	reads := make([]store.Read, 0, len(es))
	for _, e := range es {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	_, err = sv.s.Seen(r.Context(), sv.s.HumanID(), reads)
	return localapi.AckResp{Handled: h.ID}, err
}

func (sv *server) seenSent(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, errOrigin
	}
	var in struct {
		Requests []string `json:"requests"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.SeenSentAlone(r.Context(), in.Requests)
}
