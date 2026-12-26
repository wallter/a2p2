package mcpshim

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func (sh *shim) renderPage(ctx context.Context, entries []localapi.Entry, levels []localapi.RoomLevel, fetching, more int) inboxOut {
	local := ""
	if len(entries) > 0 || len(levels) > 0 {
		local = sh.localRoom(ctx)
	}
	out := localapi.ToolInboxOf(entries, fetching, more, levels, local)
	out.CompactPreviews()
	return out
}

func pageJSON(out inboxOut) (string, error) {
	if len(out.Messages) == 0 && len(out.Rooms) == 0 && len(out.Levels) == 0 && out.Note == "" {
		out.Notice = ""
	}
	return jsonOut(out)
}

// levelBeforeRead sets the level a read asks for, in a call of its own, and
// makes room in the read's budget for the list of the rooms set. listed is false
// when that list does not fit and is left out.
func (sh *shim) levelBeforeRead(ctx context.Context, in inboxIn, q *localapi.InboxReq) (levels []localapi.RoomLevel, listed bool, err error) {
	if levels, err = sh.setLevel(ctx, in.Room, in.Level); err != nil {
		return nil, false, err
	}
	var head inboxOut
	head.Levels, head.LevelsUnlisted = localapi.ToolLevels(levels, sh.localRoom(ctx))
	with, err := jsonOut(head)
	if err != nil {
		return nil, false, err
	}
	empty, err := jsonOut(inboxOut{})
	if left := q.MaxBytes - (len(with) - len(empty)); err != nil || left < node.MinInboxBytes {
		return nil, false, err
	}
	q.MaxBytes -= len(with) - len(empty)
	return levels, true, nil
}

func crowded(err error, res *localapi.InboxResp) bool {
	var refusal *localapi.Error
	if errors.As(err, &refusal) {
		return refusal.Code == node.ErrorTooLarge
	}
	return err == nil && len(res.Entries) == 1 && res.Entries[0].TextCut > 0
}

// afterLevel says of a refused read that its level is already set.
func afterLevel(err error) error {
	var refusal *localapi.Error
	if !errors.As(err, &refusal) || !refusal.User {
		return err
	}
	out := *refusal
	out.Msg = "The level was set; leave level out when you call again. " + out.Msg
	return &out
}

func (sh *shim) read(ctx context.Context, in inboxIn) (string, error) {
	capped := sh.inline
	ceil := node.MaxInboxBytes
	if capped > 0 {
		ceil = capped
	}

	bound := min(in.MaxBytes, ceil)
	if in.MaxBytes == 0 {
		bound = min(node.DefaultInboxBytes, ceil)
	}
	var note string
	switch {
	case sh.floored:
		note = floorNote
	case in.MaxBytes > ceil && capped > 0:
		note = capNote(capped)
	case in.MaxBytes > ceil:
		note = ceilingNote
	}
	q := localapi.InboxReq{Room: in.Room, Limit: in.Limit, WaitMS: int64(in.WaitSeconds) * 1000,
		MaxBytes: bound, Ceiling: capped, CompactPreviews: true, From: in.From, First: in.First,
		Older: in.worker == nil} // a worker has no tool for the history
	var levels []localapi.RoomLevel
	if in.Level != "" {
		var listed bool
		var err error
		if levels, listed, err = sh.levelBeforeRead(ctx, in, &q); err != nil {
			return "", err
		}
		if !listed {
			note = levelsNotNote
		}
	}
	var res localapi.InboxResp
	st := callOf(ctx)
	if q.WaitMS > 0 && st.Until == 0 {
		st.Until = time.Now().UnixMilli() + q.WaitMS
	}
	read := func() error {
		return sh.call(ctx, func(a string) error {
			q.Agent, q.WaitMS = a, min(q.WaitMS, max(0, st.Until-time.Now().UnixMilli()))
			res = localapi.InboxResp{}
			return sh.c.Call(ctx, "inbox", q, &res)
		})
	}
	err := read()
	// The list of the rooms set gives way to the message it would crowd out.
	if levels != nil && crowded(err, &res) {
		levels, note, q.MaxBytes = nil, levelsNotNote, bound
		err = read()
	}
	if err != nil {
		if in.Level != "" {
			err = afterLevel(err)
		}
		return "", err
	}
	text, err := sh.inboxText(ctx, in, res, levels, note, bound)
	if err != nil || len(res.Entries) == 0 {
		return text, err
	}
	seen := localapi.SeenReq{Agent: q.Agent, Entries: res.SeenEntries()}
	if in.worker != nil { // which cannot read a cut message another way
		seen.Cut, seen.Entries = true, nil
		for _, e := range res.Entries {
			seen.Entries = append(seen.Entries, localapi.SeenEntry{Key: e.Key, Version: e.Version})
		}
	}
	sh.delivered(ctx, seen)
	return text, nil
}

// delivered marks seen what an answer gives whole, once the answer is made.
func (sh *shim) delivered(ctx context.Context, seen localapi.SeenReq) {
	if len(seen.Entries) == 0 {
		return
	}
	if err := sh.c.Call(ctx, "seen", seen, nil); err != nil {
		// The answer is given all the same, and the mail comes again.
		slog.Warn("mail not marked seen", "code", localapi.RefusalOf(err).Code)
	}
}

// inboxText renders a page of unread mail within bound. What a note says gives
// way to the messages.
func (sh *shim) inboxText(ctx context.Context, in inboxIn, res localapi.InboxResp, levels []localapi.RoomLevel, note string, bound int) (string, error) {
	out := sh.renderPage(ctx, res.Entries, levels, len(res.Waiting), res.More)
	out.MoreToYou, out.Older = res.MoreToYou, localapi.ToolOlder(res.Older)
	if len(res.Entries) == 1 && res.Entries[0].TextCut > 0 {
		m := &out.Messages[0]
		m.TextCut = cutHint(m.ID, res.Entries[0].TextCut, in.worker != nil)
	}
	out.Waited = in.WaitSeconds > 0 && len(res.Entries) == 0
	empty := ""
	if note == "" && in.worker == nil && in.Level == "" {
		empty = sh.emptyNote(in.Room, res)
		note = empty
	}
	out.Note = note
	s, err := pageJSON(out)
	if err != nil || len(s) <= bound {
		if empty != "" {
			sh.mu.Lock()
			if sh.said == nil {
				sh.said = map[string]bool{}
			}
			sh.said[empty] = true
			sh.mu.Unlock()
		}
		return s, err
	}
	if note != "" {
		out.Note = ""
		s, err = pageJSON(out)
	}
	if err == nil && sh.inline > 0 && len(s) > sh.inline && len(s)+noteBytes(overNote) <= node.MaxInboxBytes {
		out.Note = overNote
		return pageJSON(out)
	}
	return s, err
}

// emptyNote says what an empty inbox does not show: earlier mail of a new
// agent, then what its levels left out. Each is said once until it changes.
func (sh *shim) emptyNote(room string, res localapi.InboxResp) string {
	notes := slices.Clone(res.Clock)
	if res.Earlier > 0 {
		label, _, _ := strings.Cut(sh.agentID(), "@")
		n, room := res.Earlier, room
		if len(res.EarlierRooms) > 0 {
			n, room = res.EarlierRooms[0].Count, res.EarlierRooms[0].Select
		}
		history := "inbox (recent: 20, with room)"
		if room != "" {
			if args, err := jsonOut(inboxIn{Room: room, Recent: 20}); err == nil {
				history = "inbox " + args
			}
		}
		notes = append(notes, node.NewHereNote(label, n, history))
	}
	if left := node.LeftOutText(res.LeftOut); left != "" {
		notes = append(notes, left+`: inbox {"skipped":true}.`)
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	for _, note := range notes {
		if !sh.said[note] {
			return note
		}
	}
	return ""
}
