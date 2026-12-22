package mcpshim

import (
	"context"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type peekOut struct {
	Notice       string     `json:"notice,omitempty"`
	Confirmed    int        `json:"confirmed,omitempty"`
	MarkedSeen   bool       `json:"marked_seen"`
	Unread       int        `json:"unread"`
	ToYou        int        `json:"to_you,omitempty"`
	Rooms        []peekRoom `json:"rooms"`
	First        []peekLine `json:"first_lines"`
	FirstOmitted int        `json:"first_lines_omitted,omitempty"`
	Levels       []levelOut `json:"levels,omitempty"`

	LevelsUnlisted int `json:"levels_unlisted,omitempty"`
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

func (sh *shim) view(ctx context.Context, in inboxIn, confirmed int) (string, error) {
	if in.Fetch != "" {
		return sh.fetch(ctx, in.Room, in.Fetch, in.WaitSeconds, confirmed)
	}

	var levels []localapi.RoomLevel
	if in.Level != "" {
		var err error
		if levels, err = sh.setLevel(ctx, in.Room, in.Level); err != nil {
			return "", err
		}
	}
	if in.Peek {
		return sh.peek(ctx, in.Room, levels, in.MaxBytes, confirmed)
	}
	var es localapi.Entries
	err := sh.call(ctx, func(a string) error {
		switch {
		case in.Thread != "":
			return sh.c.Call(ctx, "thread", localapi.ThreadReq{Agent: a, ID: in.Thread, After: in.After}, &es)
		case in.Skipped:
			return sh.c.Call(ctx, "history", localapi.HistoryReq{Agent: a, Room: in.Room, Limit: in.Recent, Before: in.Before, Skipped: true}, &es)
		}
		return sh.c.Call(ctx, "history", localapi.HistoryReq{Agent: a, Room: in.Room, Limit: in.Recent, Before: in.Before}, &es)
	})
	if err != nil {
		return "", err
	}
	if len(es.Entries) > 0 {
		sh.markRead()
	}
	out := sh.renderPage(ctx, es.Entries, levels, 0, 0)
	out.Confirmed = confirmed
	return pageJSON(out)
}

// boundedView is a view read without max_bytes: it sets the level, if one is
// given, and pages within the budget the unread inbox has by default.
func (sh *shim) boundedView(ctx context.Context, in inboxIn, confirmed int) (string, error) {
	var levels []localapi.RoomLevel
	if in.Level != "" {
		var err error
		if levels, err = sh.setLevel(ctx, in.Room, in.Level); err != nil {
			return "", err
		}
	}
	in.MaxBytes = node.DefaultInboxBytes
	if sh.inline > 0 {
		in.MaxBytes = min(in.MaxBytes, sh.inline)
	}
	return sh.viewPage(ctx, in, true, confirmed, levels)
}

// viewPage reads one budgeted view. soft marks the budget as a default, and
// confirmed and levels, done before it, are reported within it.
func (sh *shim) viewPage(ctx context.Context, in inboxIn, soft bool, confirmed int, levels []localapi.RoomLevel) (string, error) {
	head := inboxOut{Confirmed: confirmed}
	if len(levels) > 0 {
		head.Levels, head.LevelsUnlisted = localapi.ToolLevels(levels, sh.localRoom(ctx))
	}
	budget := in.MaxBytes
	if soft && (confirmed > 0 || len(levels) > 0) {
		with, err := jsonOut(head)
		if err != nil {
			return "", err
		}
		empty, err := jsonOut(inboxOut{})
		if err != nil {
			return "", err
		}
		budget = max(node.MinInboxBytes, budget-(len(with)-len(empty)))
	}
	var out inboxOut
	err := sh.call(ctx, func(agent string) error {
		out = inboxOut{}
		return sh.c.Call(ctx, "view_page", localapi.ViewReq{
			Agent: agent, Room: in.Room, Before: in.Before, Limit: in.Recent,
			Skipped: in.Skipped, Thread: in.Thread, After: in.After, MaxBytes: budget,
			Soft: soft, Ends: in.Thread != "",
		}, &out)
	})
	if err != nil {
		return "", err
	}
	out.Confirmed, out.Levels, out.LevelsUnlisted = head.Confirmed, head.Levels, head.LevelsUnlisted
	if len(out.Messages) > 0 {
		sh.markRead()
		out.CompactPreviews()
	}
	return pageJSON(out)
}

func (sh *shim) peek(ctx context.Context, room string, levels []localapi.RoomLevel, budget, confirmed int) (string, error) {
	var u localapi.Unread
	err := sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: a, Room: room, Lines: true}, &u)
	})
	if err != nil {
		return "", err
	}

	out := peekOut{Confirmed: confirmed, Rooms: []peekRoom{}}

	var local string
	if len(u.Rooms) > 0 || len(u.First) > 0 || len(levels) > 0 {
		out.Notice = notice
		local = sh.localRoom(ctx)
	}
	out.Levels, out.LevelsUnlisted = localapi.ToolLevels(levels, local)
	labels := map[string]string{}
	for _, c := range u.Rooms {
		r := ref(c.Room, c.Label, local)
		labels[c.Room] = r.Label
		out.Unread += c.Count
		out.ToYou += c.ToYou
		out.Rooms = append(out.Rooms, peekRoom{r, c.Count, c.ToYou})
	}
	out.First = peekLines(u.First, labels)
	text, err := out.encode(budget)
	if err == nil && (len(u.First) > 0 || out.Unread > 0) {
		sh.markRead()
	}
	return text, err
}

func (out peekOut) encode(budget int) (string, error) {
	text, err := jsonOut(out)
	if err != nil || budget == 0 || len(text) <= budget {
		return text, err
	}
	lines := out.First
	var best string
	for lo, hi, n := 0, len(lines), len(lines)-1; lo < hi; n = (lo + hi) / 2 {
		out.First, out.FirstOmitted = lines[:n], len(lines)-n
		text, err = jsonOut(out)
		if err != nil {
			return "", err
		}
		if len(text) > budget {
			hi = n
		} else {
			best, lo = text, n+1
		}
	}
	if best == "" {
		return "", &localapi.Error{User: true, Code: node.ErrorTooLarge, Msg: "room counts exceed max_bytes. Name one room or omit max_bytes"}
	}
	return best, nil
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

func (sh *shim) fetch(ctx context.Context, room, sha string, wait, confirmed int) (string, error) {
	var r localapi.FetchResp
	err := sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "fetch", localapi.FetchReq{Agent: agent, Room: room, SHA384: sha, WaitMS: int64(wait) * 1000}, &r)
	})
	if err != nil {
		return "", err
	}

	sh.markRead()
	type holder struct {
		Machine string `json:"machine"`
		At      string `json:"at"`
		Answer  string `json:"answer"`
	}
	type out struct {
		Confirmed int      `json:"confirmed,omitempty"`
		State     string   `json:"state"`
		Path      string   `json:"path,omitempty"`
		Name      string   `json:"name,omitempty"`
		Message   string   `json:"message,omitempty"`
		Size      int64    `json:"size"`
		Have      int64    `json:"have,omitempty"`
		From      string   `json:"from,omitempty"`
		Reason    string   `json:"reason,omitempty"`
		Holders   []holder `json:"holders,omitempty"`
		Note      string   `json:"note,omitempty"`
	}

	o := out{Confirmed: confirmed, State: r.State, Path: r.Path, Name: line(r.Name, 0), Message: r.Message, Size: r.Size, Have: r.Have,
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
