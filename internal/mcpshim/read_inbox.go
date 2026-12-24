package mcpshim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type inboxIn struct {
	worker      *worker
	From        []string `json:"from,omitempty" jsonschema:"unread: labels or label@machine"`
	First       []string `json:"first,omitempty" jsonschema:"unread: first words (case-sensitive)"`
	Room        string   `json:"room,omitempty"`
	WaitSeconds int      `json:"wait_seconds,omitempty"`
	Limit       int      `json:"limit,omitempty"`
	Thread      string   `json:"thread,omitempty" jsonschema:"message ID, omit room; its note pages the rest"`
	After       string   `json:"after,omitempty"`
	Before      string   `json:"before,omitempty" jsonschema:"oldest ID from recent/skipped"`
	Recent      int      `json:"recent,omitempty" jsonschema:"1-50 messages"`
	Level       string   `json:"level,omitempty" jsonschema:"set all|addressed|none (omit to keep; new agents start addressed)"`
	Peek        bool     `json:"peek,omitempty" jsonschema:"counts + first lines"`
	Skipped     bool     `json:"skipped,omitempty" jsonschema:"filtered by level"`
	Fetch       string   `json:"fetch,omitempty" jsonschema:"file SHA384"`
	MaxBytes    int      `json:"max_bytes,omitempty" jsonschema:"512-32000 (default 18000). Omit with fetch or view+level."`
}

const maxRecent = 50

const minWaitCap = 30

const envClaudeToolTimeout = "MCP_TOOL_TIMEOUT"

func waitCap(harness string, getenv func(string) string) int {
	if harness != harnessClaude {
		return minWaitCap
	}
	limit := int(node.MaxWait / time.Second)
	if v := strings.TrimSpace(getenv(envClaudeToolTimeout)); v != "" {
		ms, err := strconv.ParseFloat(v, 64)
		if err != nil || ms <= 0 || math.IsNaN(ms) {
			return minWaitCap
		}
		limit = int(min(float64(limit), max(0, ms/1000-10)))
	}
	return limit
}

func (in *inboxIn) prepare(maxWait int) (bool, error) {
	if in.WaitSeconds < 0 {
		return false, inputError(fmt.Sprintf("wait_seconds must be between 0 and %d", maxWait))
	}
	if in.Limit < 0 {
		return false, inputError("limit must not be negative")
	}
	if in.Recent < 0 {
		return false, inputError("recent must be between 0 and 50")
	}
	if in.Recent > maxRecent {
		in.Recent = maxRecent
	}
	if in.After != "" && in.Thread == "" {
		return false, inputError("after goes with thread: the id of the last message you read in that thread")
	}
	if in.Before != "" && in.Recent == 0 && !in.Skipped && (in.Thread == "" || in.After == "") {
		return false, inputError("before goes with recent or skipped: the id of the oldest message you read there. With thread, use it with after as the view's note says")
	}
	if in.Level != "" && in.Level != store.LevelAll && in.Level != store.LevelAddressed && in.Level != store.LevelNone {
		return false, inputError("level is all, addressed or none")
	}
	if in.MaxBytes != 0 && in.Fetch != "" {
		return false, inputError("omit max_bytes with fetch")
	}
	if in.MaxBytes != 0 && in.MaxBytes < node.MinInboxBytes {
		return false, inputError(fmt.Sprintf("omit max_bytes or set it to 0 or at least %d", node.MinInboxBytes))
	}
	history := in.Recent > 0 || in.Skipped
	if n := btoi(in.Peek) + btoi(in.Thread != "") + btoi(history); n > 1 {
		return false, inputError("peek, thread and recent or skipped are separate views: ask for one in a call (recent with skipped is one view)")
	}
	if in.Thread != "" && in.Room != "" {
		return false, inputError("the thread ID selects the room. Read with thread alone. Set room and level together in a separate peek call, since level alone affects all rooms")
	}
	viewOnly := in.Peek || in.Thread != "" || history
	if in.From != nil || in.First != nil {
		if viewOnly || in.Fetch != "" {
			return false, inputError("from and first filter unread messages only")
		}
		if in.From != nil && len(in.From) == 0 || in.First != nil && len(in.First) == 0 {
			return false, inputError("omit empty from or first lists")
		}
		if err := node.CheckInboxFilters(in.From, in.First); err != nil {
			return false, inputError(err.Error())
		}
	}
	if viewOnly && (in.Limit > 0 || in.WaitSeconds > 0) {
		omit := "limit and wait_seconds"
		if in.Limit == 0 {
			omit = "wait_seconds"
		} else if in.WaitSeconds == 0 {
			omit = "limit"
		}
		switch {
		case in.Thread != "" && in.WaitSeconds > 0:
			return false, inputError("omit " + omit + " with thread. To wait in the CLI, run a2p2 wait --as LABEL")
		case in.Thread != "":
			return false, inputError("omit limit with thread. Use after with the last message ID to continue")
		case in.Peek:
			return false, inputError("omit " + omit + " with peek. It returns counts and first lines immediately")
		case in.Limit > 0:
			return false, inputError("omit " + omit + " for history. Set recent to the number of messages (1-50)")
		default:
			return false, inputError("omit wait_seconds for history. Recent and skipped messages return immediately")
		}
	}

	if in.Fetch != "" {
		if viewOnly || in.Level != "" || in.Limit > 0 {
			return false, inputError("fetch accepts only room and wait_seconds")
		}
		if err := node.CheckFetchSHA384(in.Fetch); err != nil {
			return false, inputError(err.Error())
		}
	}
	for _, id := range []string{in.Thread, in.After, in.Before} {
		if id != "" {
			if err := node.CheckMessagePrefix(id); err != nil {
				return false, inputError(err.Error())
			}
		}
	}
	if in.MaxBytes > 0 && viewOnly && in.Level != "" {
		return false, inputError("with max_bytes on a view, pass level in a separate call")
	}

	in.WaitSeconds = min(in.WaitSeconds, maxWait)
	return viewOnly, nil
}

func (sh *shim) inbox(ctx context.Context, in inboxIn) (string, error) {
	viewOnly, err := in.prepare(sh.maxWait)
	if err != nil {
		return "", err
	}
	if in.MaxBytes > 0 && viewOnly {
		in.MaxBytes = min(in.MaxBytes, node.MaxInboxBytes)
		if sh.inline > 0 {
			in.MaxBytes = min(in.MaxBytes, sh.inline)
		}
		if !in.Peek {
			return sh.viewPage(ctx, in, false, nil)
		}
	}

	if in.worker != nil {
		if err := in.worker.setLevel(ctx); err != nil {
			return "", err
		}
	}

	if !viewOnly && in.Fetch == "" {
		return sh.read(ctx, in)
	}
	// after alone on a thread reads all that follows, as it always has.
	bounded := viewOnly && !in.Peek && in.MaxBytes == 0 && (in.After == "" || in.Before != "")
	if bounded {
		return sh.boundedView(ctx, in)
	}
	return sh.view(ctx, in)
}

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

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (sh *shim) setLevel(ctx context.Context, room, level string) ([]localapi.RoomLevel, error) {
	var ls localapi.LevelResp
	err := sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "level", localapi.LevelReq{Agent: a, Room: room, Level: level}, &ls)
	})
	if ls.Levels == nil {
		ls.Levels = []localapi.RoomLevel{}
	}
	return ls.Levels, err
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
	notes := make([]string, 0, 2)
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
