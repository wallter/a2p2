package localapi

import (
	"github.com/wallter/a2p2/internal/node"
)

type (
	Request struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Action      string `json:"action"`
		Room        string `json:"room"`
		RoomLabel   string `json:"room_label"`
		Node        string `json:"node"`
		Fingerprint string `json:"fingerprint"`
		Name        string `json:"name,omitempty"`

		NameFrom string `json:"name_from,omitempty"`
		Created  string `json:"created,omitempty"`
		Deadline string `json:"deadline,omitempty"`

		Text string `json:"text"`

		Warning string `json:"warning,omitempty"`

		Agent       string        `json:"agent,omitempty"`
		To          []string      `json:"to,omitempty"`
		Members     int           `json:"members,omitempty"`
		ReplyTo     string        `json:"reply_to,omitempty"`
		ReplyAuthor string        `json:"reply_author,omitempty"`
		Replaces    *Replaced     `json:"replaces,omitempty"`
		TextLine    string        `json:"text_line,omitempty"`
		Body        string        `json:"body,omitempty"`
		Files       []RequestFile `json:"files,omitempty"`
		Terms       string        `json:"terms,omitempty"`
	}

	Replaced struct {
		ID      string `json:"id"`
		Version string `json:"version,omitempty"`
		Line    string `json:"line"`
	}

	RequestFile struct {
		Path   string `json:"path"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA384 string `json:"sha384"`

		Kept bool `json:"kept,omitempty"`
		// Links counts the names the file had on disk when the agent asked.
		Links int `json:"links,omitempty"`
	}

	RequestsResp struct {
		Requests []Request `json:"requests"`
	}

	ConfirmReq struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`

		NotCaughtUpOK bool `json:"not_caught_up_ok,omitempty"`

		Terms string `json:"terms,omitempty"`

		Text string `json:"text,omitempty"`
	}

	ConfirmResp struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Reason string `json:"reason,omitempty"`
		Effect string `json:"effect,omitempty"`
	}

	WaitReq struct {
		WaitMS int64 `json:"wait_ms,omitempty"`
	}

	Alert struct {
		Kind  string `json:"kind"`
		ID    string `json:"id"`
		Room  string `json:"room"`
		Text  string `json:"text"`
		Since string `json:"since,omitempty"`

		Node string `json:"node,omitempty"`
	}

	AlertsResp struct {
		Alerts []Alert `json:"alerts"`
	}
)

func RequestOf(q node.RequestView) Request {
	out := Request{ID: q.ID, Kind: q.Kind, Action: q.Action, Room: q.Room, RoomLabel: q.RoomLabel, Node: q.Machine,
		Fingerprint: q.Fingerprint, Name: q.Name, NameFrom: q.NameFrom,
		Created: Time(q.Created), Deadline: Time(q.Deadline), Text: q.Text, Warning: q.Warning}
	if s := q.Send; s != nil {
		out.Agent, out.To, out.ReplyTo, out.TextLine, out.Terms = s.Agent, s.To, s.Parent, s.TextLine, s.Terms
		out.ReplyAuthor, out.Body = s.ParentAuthor, s.Body
		if s.Everyone {
			out.To, out.Members = []string{node.Everyone}, s.Members
		}
		if s.Replaces != "" {
			out.Replaces = &Replaced{ID: s.Replaces, Version: s.Base, Line: s.ReplacesLine}
		}
		for _, f := range s.Files {
			out.Files = append(out.Files, RequestFile{Path: f.Path, Name: f.Name, Size: f.Size, SHA384: f.SHA384, Kept: f.Kept, Links: f.Links})
		}
	}
	return out
}

func AlertsOf(as []node.Alert) []Alert {
	out := make([]Alert, 0, len(as))
	for _, a := range as {
		out = append(out, alertOf(a))
	}
	return out
}

func RequestsOf(qs []node.RequestView) []Request {
	out := make([]Request, 0, len(qs))
	for _, q := range qs {
		out = append(out, RequestOf(q))
	}
	return out
}

func alertOf(a node.Alert) Alert {
	return Alert{Kind: a.Kind, ID: a.ID, Room: a.Room, Text: a.Text, Since: Time(a.Since), Node: a.Node}
}
