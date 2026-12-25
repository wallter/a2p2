package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
)

// computers lists the computers that can be controlled from here. The page asks
// only while the list is open; again is set by the person who looks once more.
func (sv *server) computers(r *http.Request) (any, error) {
	return localapi.ComputersOf(sv.others.List(r.Context(), r.URL.Query().Get("again") == "1")), nil
}

// elsewhere does one operation of remote.Ops on another computer, and nothing
// but these. A write has the key that the page made for it.
func (sv *server) elsewhere(r *http.Request) (any, error) {
	if r.Method == http.MethodPost && !sameOrigin(r) {
		return nil, errOrigin
	}
	q, err := RemoteRequest(r)
	if err != nil {
		return nil, err
	}
	out, err := sv.others.Ask(r.Context(), r.PathValue("computer"), q)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RemoteRequest reads the operation that the path of r names, with its fields.
// The caller has checked the Origin of a write.
func RemoteRequest(r *http.Request) (q remote.Request, err error) {
	op, ok := remote.Find(r.PathValue("op"))
	write := r.Method == http.MethodPost
	if !ok || write != op.Acts {
		return q, &node.UserError{Msg: "the page cannot ask this of another computer"}
	}
	listed := strings.Fields(op.Fields)
	write = op.Needs == remote.Write
	if write {
		listed = append(listed, "key")
	}
	in, err := fieldsOf(r, listed)
	if err != nil {
		return q, err
	}
	q.Op = op.Name
	if write {
		var key string
		if json.Unmarshal(in["key"], &key) != nil || key == "" {
			return q, &node.UserError{Msg: "a write to another computer needs a key"}
		}
		delete(in, "key")
		q.Key = remote.WriteKey("page", key)
	}
	q.Args, err = json.Marshal(in)
	return q, err
}

// otherStatus makes a refusal of a write a 4xx, and one after which nobody
// knows whether it was done a 5xx, as the page tells them apart.
func otherStatus(code string) int {
	switch code {
	case remote.CodeNotAllowed:
		return http.StatusForbidden
	case remote.StateUnreachable, remote.CodeFailed, remote.CodeBusy:
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}
