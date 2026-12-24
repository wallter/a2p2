package web

import (
	"context"
	"net/http"
	"slices"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func (sv *server) send(r *http.Request) (any, error) {
	var in struct {
		Room    string   `json:"room"`
		Text    string   `json:"text"`
		To      []string `json:"to"`
		ReplyTo string   `json:"reply_to"`

		ReplyVersion string `json:"reply_version"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	msg := node.SendInput{Agent: sv.s.HumanID(), Room: in.Room, Text: in.Text, To: in.To, ReplyTo: in.ReplyTo,
		ReplyVersion: in.ReplyVersion}
	m, err := sv.s.Send(r.Context(), msg)
	if err != nil {
		return nil, err
	}
	notes := sv.s.SendNotes(r.Context(), msg, m)
	if in.ReplyTo != "" {
		// The reply is written: a failed report is told, and fails nothing.
		if _, err := sv.s.Ack(r.Context(), msg.Agent, in.ReplyTo, m.ReplyVersion); err != nil && !node.NotAddressed(err) {
			logErr(r, err)
			notes = append(notes, "Your reply is sent, but the message is not reported handled.")
		}
	}
	return localapi.SendResp{ID: m.ID, Room: m.Room, To: sv.s.AgentIDs(r.Context(), m.To), Notes: notes}, nil
}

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
	reads := make([]store.Read, 0, len(in.Entries))
	for _, e := range in.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	want := map[string]string{}
	for _, rd := range reads {
		want[rd.Key] = rd.Version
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

func (sv *server) confirm(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "a decision must come from the page itself (its exact Origin)"}
	}
	var in struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
		Text    string `json:"text"`

		NotCaughtUpOK bool `json:"not_caught_up_ok"`

		Terms string `json:"terms"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}

	c, err := sv.s.Confirm(r.Context(), in.ID, in.Approve, in.NotCaughtUpOK, in.Terms, in.Text)
	return localapi.ConfirmResp{ID: c.ID, State: c.State, Reason: c.Reason, Effect: c.Effect}, err
}

func (sv *server) dismissPermission(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "this must come from the page itself (its exact Origin)"}
	}
	var in localapi.AllowDismissReq
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.DismissAllow(r.Context(), in.ID, in.Rev)
}

func (sv *server) seenSent(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "this must come from the page itself (its exact Origin)"}
	}
	var in struct {
		Requests []string `json:"requests"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.SeenSentAlone(r.Context(), in.Requests)
}

func (sv *server) roomFiles(r *http.Request) (any, error) {
	var in struct {
		Room string `json:"room"`
		Mode string `json:"mode"`
		Ask  *bool  `json:"ask"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if (in.Mode != "" || in.Ask != nil) && !sameOrigin(r) {
		return nil, &node.UserError{Msg: "a files setting must come from the page itself (its exact Origin)"}
	}
	if in.Mode != "" && in.Ask != nil {
		return nil, &node.UserError{Code: node.ErrorInvalid, Msg: "set mode or ask, not both at once"}
	}
	if in.Ask != nil {
		v, err := sv.s.AskBeforeFiles(r.Context(), in.Room, *in.Ask)
		return localapi.RoomFilesOf(v), err
	}
	v, err := sv.s.RoomFiles(r.Context(), in.Room, in.Mode)
	return localapi.RoomFilesOf(v), err
}
