package mcpshim

// peek: inbox with peek — unread counts per room and the first lines of
// each room's unread.

import (
	"context"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// peek is inbox with peek: unread counts per room and up to ten first
// lines, in room or every room. It marks nothing (U4).
func (sh *shim) peek(ctx context.Context, room string, levels []localapi.RoomLevel) (string, error) {
	var u localapi.Unread
	err := sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: a, Room: room, Lines: true}, &u)
	})
	if err != nil {
		return "", err
	}
	// The daemon resolves room and counts only it, before taking first
	// lines, so a quiet room's lines are not crowded out by another's.
	out := peekOut{Notice: notice, Rooms: []peekRoom{}, First: []peekLine{}}
	out.Levels, out.LevelsUnlisted = localapi.ToolLevels(levels, sh.localRoom(ctx))
	labels := map[string]string{}
	local := sh.localRoom(ctx)
	for _, c := range u.Rooms {
		r := ref(c.Room, c.Label, local)
		labels[c.Room] = r.Label
		out.Unread += c.Count
		out.Rooms = append(out.Rooms, peekRoom{r, c.Count})
	}
	out.First = append(out.First, peekLines(u.First, labels)...)
	return jsonOut(out)
}

// peekLines are the first lines of peek, each saying whether its author
// is on this machine as the daemon decided it from the full key.
func peekLines(first []localapi.FirstLine, labels map[string]string) []peekLine {
	var out []peekLine
	for _, f := range first {
		id := f.ID
		if !f.IDsFull {
			id = node.ShortID(id)
		}
		out = append(out, peekLine{ID: id, Room: labels[f.Room], From: line(f.From, 0),
			Edited: f.Edited, ChangedBy: line(f.ChangedBy, 0), ChangedByPerson: localapi.ToolChangedByPerson(f.ChangedBy, f.FromThisMachine, f.RelayedBy),
			FromThisMachine: f.FromThisMachine, Person: localapi.ToolAuthorPerson(f.From, f.ChangedBy, f.FromThisMachine, f.RelayedBy), IDShared: f.IDShared, Line: line(f.Line, 0)})
	}
	return out
}
