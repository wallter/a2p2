package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// pageCall is a call of the local API that the page may make.
type pageCall struct {
	route, call string
	// fields are the only ones a request may hold: any other is refused.
	fields string
	// asPerson: the server names the person as the acting agent. A call without
	// it takes no agent, or acts for none.
	asPerson bool
	// decision: only the page itself may ask, proved by its exact Origin.
	decision bool
	then     func(sv *server, r *http.Request, in fields, out any) any
}

type fields map[string]json.RawMessage

// pageCalls is all that the page reaches of the local API. What stays refused,
// by call:
//   - history: skipped, from, max_bytes; a search acts for no agent, so it
//     records nothing as shown;
//   - thread: after, before, max_bytes, soft, ends;
//   - send: names, replaces, choices, allow_secret, files, client_ref.
//
// The others list every field of their request.
var pageCalls = []pageCall{
	{route: "GET /api/history", call: "history", fields: "room before limit", asPerson: true},
	{route: "GET /api/search", call: "history", fields: "match room before limit"},
	{route: "GET /api/thread", call: "thread", fields: "id", asPerson: true},
	{route: "GET /api/trace", call: "trace", fields: "id"},
	{route: "POST /api/send", call: "send", fields: "room text to reply_to reply_version", asPerson: true, then: (*server).replied},
	{route: "POST /api/confirm", call: "confirm", fields: "id approve text terms not_caught_up_ok", decision: true},
	{route: "POST /api/permission/dismiss", call: "allow/dismiss", fields: "id rev", decision: true},
	{route: "POST /api/room-files", call: "room/files", fields: "room mode ask", decision: true},
}

var errOrigin = &node.UserError{Msg: "this must come from the page itself (its exact Origin)"}

func (sv *server) listed(c pageCall, call localapi.Call) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		if c.decision && !sameOrigin(r) {
			return nil, errOrigin
		}
		in, err := fieldsOf(r, strings.Fields(c.fields))
		if err != nil {
			return nil, err
		}
		if c.asPerson {
			in["agent"], _ = json.Marshal(sv.s.HumanID())
		}
		out, err := call(r.Context(), func(req any) error {
			if b, _ := json.Marshal(in); json.Unmarshal(b, req) != nil {
				return errBody
			}
			return nil
		})
		if err == nil && c.then != nil {
			out = c.then(sv, r, in, out)
		}
		return out, err
	}
}

// fieldsOf reads the query of a GET or the body of a POST. Names count as
// written: encoding/json would take "Agent" for agent.
func fieldsOf(r *http.Request, listed []string) (fields, error) {
	in := fields{}
	if r.Method == http.MethodPost {
		if err := decode(r, &in); err != nil {
			return nil, err
		}
	} else {
		for name, vs := range r.URL.Query() {
			if _, err := strconv.Atoi(vs[0]); name == "limit" && err == nil {
				in[name] = json.RawMessage(vs[0])
			} else {
				in[name], _ = json.Marshal(vs[0])
			}
		}
	}
	kept := fields{}
	for name, v := range in {
		if !slices.Contains(listed, name) {
			return nil, &node.UserError{Msg: fmt.Sprintf("the page cannot set %.40q here", name)}
		}
		kept[name] = v
	}
	return kept, nil
}

// replied reports the message handled that a reply answers.
func (sv *server) replied(r *http.Request, in fields, out any) any {
	var parent, version string
	_ = json.Unmarshal(in["reply_to"], &parent)
	_ = json.Unmarshal(in["reply_version"], &version)
	if parent == "" {
		return out
	}
	sent := out.(localapi.SendResp)
	// The reply is written: a failed report is told, and fails nothing.
	if _, err := sv.s.Ack(r.Context(), sv.s.HumanID(), parent, version); err != nil && !node.NotAddressed(err) {
		logErr(r, err)
		sent.Notes = append(sent.Notes, "Your reply is sent, but the message is not reported handled.")
	}
	return sent
}
