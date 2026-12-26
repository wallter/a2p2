package mcpshim

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func renderPage(entries []localapi.Entry, fetching, more int) inboxOut {
	out := localapi.ToolInboxOf(entries, fetching, more)
	out.CompactPreviews()
	return out
}

func pageJSON(out inboxOut) (string, error) {
	if len(out.Messages) == 0 && out.Note == "" {
		out.Notice = ""
	}
	return jsonOut(out)
}

// tooLarge reports whether a page was refused for the size of its first entry.
func tooLarge(err error) bool {
	var refusal *localapi.Error
	return errors.As(err, &refusal) && refusal.Code == node.ErrorTooLarge
}

func (sh *shim) read(ctx context.Context, in inboxIn) (string, error) {
	ceil := node.MaxInboxBytes
	if sh.inline > 0 {
		ceil = sh.inline
	}
	bound := min(cmp.Or(in.MaxBytes, sh.page), ceil)
	var note string
	if sh.floored {
		note = floorNote
	}
	q := localapi.InboxReq{Room: in.Room, WaitMS: int64(in.WaitSeconds) * 1000,
		MaxBytes: bound, Ceiling: sh.inline, CompactPreviews: true, From: in.From,
		Older: in.worker == nil} // a worker has no tool for the history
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
	// A first entry larger than a usual page comes alone, at the most a page holds.
	if tooLarge(err) && in.MaxBytes == 0 && bound < ceil {
		q.MaxBytes, q.Limit = ceil, 1
		err = read()
	}
	if err != nil {
		return "", err
	}
	text, err := sh.inboxText(ctx, in, res, note, bound)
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
func (sh *shim) inboxText(ctx context.Context, in inboxIn, res localapi.InboxResp, note string, bound int) (string, error) {
	out := renderPage(res.Entries, len(res.Waiting), res.More)
	out.MoreToYou, out.Older = res.MoreToYou, localapi.ToolOlder(res.Older)
	if len(res.Entries) == 1 && res.Entries[0].TextCut > 0 {
		m := &out.Messages[0]
		m.TextCut = cutHint(m.ID, res.Entries[0].TextCut, in.worker != nil)
	}
	out.Waited = in.WaitSeconds > 0 && len(res.Entries) == 0
	empty := ""
	if note == "" && in.worker == nil {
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
