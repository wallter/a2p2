package mcpshim

import (
	"context"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type peekOut struct {
	Notice     string     `json:"notice,omitempty"`
	MarkedSeen bool       `json:"marked_seen"`
	Unread     int        `json:"unread"`
	ToYou      int        `json:"to_you,omitempty"`
	Rooms      []peekRoom `json:"rooms"`
	First      []peekLine `json:"first_lines"`
}

type peekRoom struct {
	roomRef
	Unread int `json:"unread"`
	ToYou  int `json:"to_you,omitempty"`
}

type peekLine struct {
	ID   string `json:"id"`
	Room string `json:"room_label"`
	From string `json:"from"`

	Edited          bool   `json:"edited,omitempty"`
	ChangedBy       string `json:"changed_by,omitempty"`
	ChangedByPerson string `json:"changed_by_person,omitempty"`
	FromThisMachine bool   `json:"from_this_machine"`
	Person          string `json:"person,omitempty"`
	IDShared        bool   `json:"id_shared,omitempty"`
	Line            string `json:"line"`
}

// view reads all of a thread that follows one message.
func (sh *shim) view(ctx context.Context, in inboxIn) (string, error) {
	var es localapi.Entries
	var agent string
	err := sh.call(ctx, func(a string) error {
		agent = a
		return sh.c.Call(ctx, "thread", localapi.ThreadReq{Agent: a, ID: in.Thread, After: in.After}, &es)
	})
	if err != nil {
		return "", err
	}
	text, err := pageJSON(renderPage(es.Entries, 0, 0))
	if err == nil {
		sh.delivered(ctx, localapi.SeenReq{Agent: agent, Entries: es.Completed()})
	}
	return text, err
}

// viewPage reads one page of a thread or of the history, within the budget the
// unread inbox has by default. An entry larger than that comes whole.
func (sh *shim) viewPage(ctx context.Context, in inboxIn) (string, error) {
	budget := sh.page
	if sh.inline > 0 {
		budget = min(budget, sh.inline)
	}
	var out inboxOut
	var agent string
	err := sh.call(ctx, func(a string) error {
		agent, out = a, inboxOut{}
		return sh.c.Call(ctx, "view_page", localapi.ViewReq{
			Agent: agent, Room: in.Room, Before: in.Before, Limit: in.Recent,
			Skipped: in.Skipped, Thread: in.Thread, After: in.After, MaxBytes: budget,
			Soft: true, Ends: in.Thread != "",
		}, &out)
	})
	if err != nil {
		return "", err
	}
	seen := localapi.SeenReq{Agent: agent, Entries: out.Completed}
	out.Completed = nil
	if len(out.Messages) > 0 {
		out.CompactPreviews()
	}
	text, err := pageJSON(out)
	if err == nil {
		sh.delivered(ctx, seen)
	}
	return text, err
}

func (sh *shim) peek(ctx context.Context, room string) (string, error) {
	var u localapi.Unread
	err := sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: a, Room: room, Lines: true}, &u)
	})
	if err != nil {
		return "", err
	}

	out := peekOut{Rooms: []peekRoom{}}
	if len(u.Rooms) > 0 || len(u.First) > 0 {
		out.Notice = notice
	}
	labels := map[string]string{}
	for _, c := range u.Rooms {
		r := ref(c.Label)
		labels[c.Room] = r.Label
		out.Unread += c.Count
		out.ToYou += c.ToYou
		out.Rooms = append(out.Rooms, peekRoom{r, c.Count, c.ToYou})
	}
	out.First = peekLines(u.First, labels)
	return jsonOut(out)
}

func peekLines(first []localapi.FirstLine, labels map[string]string) []peekLine {
	out := make([]peekLine, 0, len(first))
	for _, f := range first {
		id := f.ID
		if !f.IDsFull {
			id = node.ShortID(id)
		}
		out = append(out, peekLine{ID: id, Room: labels[f.Room], From: line(f.From, 0),
			Edited: f.Edited, ChangedBy: line(f.ChangedBy, 0), ChangedByPerson: localapi.ToolChangedByPerson(f.ChangedBy, f.FromThisMachine),
			FromThisMachine: f.FromThisMachine, Person: localapi.ToolTextPerson(f.From, f.ChangedBy, f.FromThisMachine), IDShared: f.IDShared, Line: line(f.Line, 0)})
	}
	return out
}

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

	o := out{State: r.State, Path: r.Path, Name: line(r.Name, 0), Message: r.Message, Size: r.Size, Have: r.Have,
		From: machineID(r.From, r.FromShared == nil || *r.FromShared), Reason: r.Reason}
	for i, h := range r.Holders {
		if i >= maxListed {
			break
		}
		o.Holders = append(o.Holders, holder{machineID(h.Node, h.IDShared == nil || *h.IDShared), h.At, h.Answer})
	}
	if r.State == node.FetchHere {
		o.Note = noteFetched
	} else {
		o.Note = r.Advice()
	}
	return jsonOut(o)
}
