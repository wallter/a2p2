package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func (sv *server) state(r *http.Request) (any, error) {

	run, _ := sv.ss.runOf(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	query := r.URL.Query()
	if query.Get("check") == "1" {
		return map[string]string{"run": run}, nil
	}
	ctx := r.Context()
	in, err := sv.s.LookAtPage(ctx, &sv.looks, query.Get("room"))
	if err != nil {
		return nil, err
	}
	questions := in.Questions
	page, err := sv.s.PageStatus(ctx, questions)
	if err != nil {
		return nil, err
	}
	st := page.Status

	for i := range st.Agents {
		st.Agents[i].Cwd = ""
	}
	status := localapi.StatusOf(st, sv.s.Addrs(), localapi.Info{})
	status.Listeners, _ = sv.s.Listeners(st.Agents)
	out := map[string]any{"status": status, "run": run}
	out["agents_omitted"] = st.AgentsOmitted
	// The page applies node.AgentActive's rule itself, to activity it combines
	// from several places, so it takes the window from here.
	out["idle_after_s"] = int(node.IdleAfter / time.Second)
	out["room_activity"], out["human_mentions"] = page.RoomActivity, in.Mentions
	out["history_version"] = fmt.Sprintf("%d/%d", page.HistoryVersion, page.ExpiredThrough)
	unread := make([]localapi.Entry, 0, len(in.Entries))
	for _, e := range in.Entries {
		unread = append(unread, localapi.EntryOf(e))
	}
	alerts := []localapi.Alert{}
	for _, a := range page.Alerts {
		alerts = append(alerts, localapi.AlertOf(a))
	}
	requests := []localapi.Request{}
	for _, q := range page.Requests {
		requests = append(requests, localapi.RequestOf(q))
	}
	out["unread"], out["unread_counts"] = unread, in.Counts
	out["waiting"], out["alerts"], out["requests"] = in.Waiting, alerts, requests

	n := 0
	for i := range questions {
		if node.Asks(questions[i]) {
			n++
		}
	}
	asked := make([]localapi.Entry, 0, n)
	replies := make([]localapi.Entry, 0, len(questions)-n)
	for _, e := range questions {
		if node.Asks(e) {
			asked = append(asked, localapi.EntryOf(e))
		} else {
			replies = append(replies, localapi.EntryOf(e))
		}
	}
	out["questions"], out["replies"] = asked, replies

	if out["sent"], err = sv.sentAlone(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func (sv *server) writers(r *http.Request) (any, error) {
	ws, err := sv.s.PageWriters(r.Context(), r.URL.Query().Get("room"))
	if err != nil {
		return nil, err
	}
	out := make([]localapi.Writer, 0, len(ws))
	for _, w := range ws {
		out = append(out, localapi.Writer{Agent: w.Agent, LastSeen: localapi.Time(w.Last), Listening: w.Listening})
	}
	return out, nil
}

func (sv *server) sentAlone(ctx context.Context) (any, error) {
	type file struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	type sent struct {
		Request string `json:"request"`
		Agent   string `json:"agent"`
		Room    string `json:"room"`
		Message string `json:"message"`
		At      string `json:"at"`
		Files   []file `json:"files"`
	}
	out := []sent{}
	xs, err := sv.s.SentAlone(ctx)
	for _, x := range xs {
		o := sent{Request: x.Request, Agent: x.Agent, Room: x.Room, Message: x.Message, At: localapi.Time(x.At)}
		for _, f := range x.Files {
			o.Files = append(o.Files, file{f.Name, f.Size})
		}
		out = append(out, o)
	}
	return out, err
}

func entries(es []node.Entry, err error) (any, error) {
	out := make([]localapi.Entry, 0, len(es))
	for _, e := range es {
		out = append(out, localapi.EntryOf(e))
	}
	return map[string]any{"entries": out}, err
}

// history is the newest messages of a room or, with q, the newest that hold that
// text, in every room unless one is named. A search only lists: it records nothing
// as shown.
func (sv *server) history(r *http.Request) (any, error) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if text := q.Get("q"); text != "" {
		return entries(sv.s.Search(r.Context(), "", q.Get("room"), text, q.Get("before"), limit))
	}
	return entries(sv.s.History(r.Context(), sv.s.HumanID(), q.Get("room"), q.Get("before"), limit))
}

func (sv *server) thread(r *http.Request) (any, error) {
	return entries(sv.s.Thread(r.Context(), sv.s.HumanID(), r.URL.Query().Get("id"), ""))
}

func (sv *server) trace(r *http.Request) (any, error) {
	t, err := sv.s.Trace(r.Context(), r.URL.Query().Get("id"))
	return localapi.TraceOf(t), err
}
