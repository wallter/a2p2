package web

import (
	"net/http"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func (sv *server) seen(r *http.Request) (any, error) {
	var in struct {
		Room    string               `json:"room"`
		Entries []localapi.SeenEntry `json:"entries"`
	}
	if err := Decode(r, &in); err != nil {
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
	if _, err := sv.s.ShowPerson(r.Context(), &sv.looks, in.Room, func(e node.Entry) bool {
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

func (sv *server) ack(r *http.Request) (any, error) {
	var in struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := Decode(r, &in); err != nil {
		return nil, err
	}
	h, err := sv.s.PersonAck(r.Context(), &sv.looks, in.ID, in.Version)
	return localapi.AckResp{Handled: h.ID}, err
}

func (sv *server) seenSent(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, errOrigin
	}
	var in struct {
		Requests []string `json:"requests"`
	}
	if err := Decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.SeenSentAlone(r.Context(), in.Requests)
}

// answerPrompt takes an answer only from the page itself, by its exact Origin.
func (sv *server) answerPrompt(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, errOrigin
	}
	var in localapi.PromptAnswer
	if err := Decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.AnswerPromptHere(r.Context(), sv.s, sv.board, in)
}
