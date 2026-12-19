package mcpshim

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/display"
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
	Thread      string   `json:"thread,omitempty" jsonschema:"message ID, omit room. Page with after=last ID"`
	After       string   `json:"after,omitempty"`
	Before      string   `json:"before,omitempty" jsonschema:"oldest ID from recent/skipped"`
	Recent      int      `json:"recent,omitempty" jsonschema:"1-50 messages"`
	Level       string   `json:"level,omitempty" jsonschema:"set all|addressed|none (omit to keep; new agents start addressed)"`
	Peek        bool     `json:"peek,omitempty" jsonschema:"counts + first lines"`
	Skipped     bool     `json:"skipped,omitempty" jsonschema:"filtered by level"`
	Fetch       string   `json:"fetch,omitempty" jsonschema:"file SHA384"`
	MaxBytes    int      `json:"max_bytes,omitempty" jsonschema:"512-32000 (default 18000). Omit with fetch or view+seen/level."`
	Seen        string   `json:"seen,omitempty"`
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

type peekOut struct {
	Notice       string     `json:"notice,omitempty"`
	Confirmed    int        `json:"confirmed,omitempty"`
	MarkedSeen   bool       `json:"marked_seen"`
	Unread       int        `json:"unread"`
	Rooms        []peekRoom `json:"rooms"`
	First        []peekLine `json:"first_lines"`
	FirstOmitted int        `json:"first_lines_omitted,omitempty"`
	Levels       []levelOut `json:"levels,omitempty"`

	LevelsUnlisted int `json:"levels_unlisted,omitempty"`
}

type peekRoom struct {
	roomRef
	Unread int `json:"unread"`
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
	if in.Before != "" && in.Recent == 0 && !in.Skipped {
		return false, inputError("before goes with recent or skipped: the id of the oldest message you read there")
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
	if in.Seen != "" && !seenToken.MatchString(in.Seen) {
		return false, inputError("seen is the seen of an earlier inbox result, as it was given")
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
			return false, inputError("omit " + omit + " with thread. To wait in the CLI, use a2p2 inbox --as LABEL --thread ID --wait SECONDS")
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
			return false, inputError("fetch accepts only room, wait_seconds and seen")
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
	if in.MaxBytes > 0 && viewOnly && (in.Seen != "" || in.Level != "") {
		return false, inputError("with max_bytes on a view, pass seen or level in a separate call")
	}

	in.WaitSeconds = min(in.WaitSeconds, maxWait)
	return viewOnly, nil
}

func (sh *shim) inbox(ctx context.Context, in inboxIn) (string, error) {
	sh.mu.Lock()
	sh.activeInbox++
	sh.mu.Unlock()
	defer func() {
		sh.mu.Lock()
		sh.activeInbox--
		sh.mu.Unlock()
	}()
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
			return sh.viewPage(ctx, in)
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
	confirmed := 0
	if in.Seen != "" {
		receipt, _, err := sh.confirm(ctx, in.Seen, nil)
		if err != nil {
			return "", err
		}
		confirmed = receipt.Confirmed
	}
	text, err := sh.view(ctx, in, confirmed)
	return text, afterConfirmation(confirmed, err)
}

func afterConfirmation(n int, err error) error {
	var refusal *localapi.Error
	if n <= 0 || !errors.As(err, &refusal) || !refusal.User {
		return err
	}
	out := *refusal
	out.Msg = localapi.AfterConfirmation(n, out.Msg)
	return &out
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

func (sh *shim) viewPage(ctx context.Context, in inboxIn) (string, error) {
	var out inboxOut
	err := sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "view_page", localapi.ViewReq{
			Agent: agent, Room: in.Room, Before: in.Before, Limit: in.Recent,
			Skipped: in.Skipped, Thread: in.Thread, After: in.After, MaxBytes: in.MaxBytes,
		}, &out)
	})
	if err != nil {
		return "", err
	}
	if len(out.Messages) > 0 {
		sh.markRead()
		out.CompactPreviews()
	}
	return pageJSON(out)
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
	if err == nil {
		sh.mu.Lock()
		sh.lastFiltered = ""
		sh.mu.Unlock()
	}
	return ls.Levels, err
}

var ceilingNote = fmt.Sprintf("max_bytes above %d was read as %d, the most one result holds.", node.MaxInboxBytes, node.MaxInboxBytes)

const (
	harnessClaude     = "claude"
	envClaudeLimit    = "MAX_MCP_OUTPUT_TOKENS"
	claudeLimit       = 25000
	claudeInlineSlack = 1000
)

func inlineCap(harness string, getenv func(string) string) (cap int, floored bool) {
	if harness != harnessClaude {
		return 0, false
	}
	cap = min(claudeLimitOf(getenv(envClaudeLimit))-claudeInlineSlack, node.MaxInboxBytes)
	if cap < node.MinInboxBytes {
		return node.MinInboxBytes, true
	}
	return cap, false
}

var limitNumber = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?`)

func claudeLimitOf(v string) int {
	v = strings.TrimSpace(v)
	limit := float64(claudeLimit)
	consider := func(f float64) {
		if f > 0 && !math.IsInf(f, 0) && !math.IsNaN(f) {
			limit = min(limit, f)
		}
	}
	if m := limitNumber.FindString(v); m != "" {
		if f, err := strconv.ParseFloat(m, 64); err == nil {
			consider(f)
		}
	}
	if i, err := strconv.ParseInt(v, 0, 64); err == nil {
		consider(float64(i))
	}
	return int(limit)
}

func capNote(cap int) string {
	return fmt.Sprintf("max_bytes above %d was read as %d, the most this harness shows inline.", cap, cap)
}

const (
	unknownSeenNote = "No page confirmed. This session has no pending page for that seen token."
	againNote       = "%d shown before. Return seen after review."
	floorNote       = "MAX_MCP_OUTPUT_TOKENS is below one page: read at 512 bytes, the least."
	overNote        = "This result is larger than this harness shows inline: one entry's fields besides its text pass it, so it came alone without its text. If it was saved to a file, read the file."
	levelsNotNote   = "The level was set; the rooms set are not listed, to fit."
)

func noteBytes(note string) int {
	s, _ := localapi.ToolJSON(localapi.ToolInbox{Note: note})
	e, _ := localapi.ToolJSON(localapi.ToolInbox{})
	return len(s) - len(e)
}

func cutHint(id string, omitted int, worker bool) string {
	if worker {
		return fmt.Sprintf("%d rendered bytes omitted. Use send to ask your lead for missing context.", omitted)
	}
	return fmt.Sprintf(`%d rendered bytes omitted. Read the uncapped thread with inbox {"thread":%q} or a2p2 inbox --thread %s`, omitted, id, id)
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
		MaxBytes: bound, Level: in.Level, Ceiling: capped, CompactPreviews: true, From: in.From, First: in.First}
	var receipt localapi.SeenResp
	known := true
	if in.Seen != "" {
		var next *localapi.InboxReq
		if q.WaitMS == 0 && q.Level == "" {
			next = &q
		}
		var err error
		receipt, known, err = sh.confirm(ctx, in.Seen, next)
		if err != nil {
			return "", err
		}
	}
	res := receipt.Next
	if res == nil {

		res = &localapi.InboxResp{}
		err := sh.call(ctx, func(a string) error {
			q.Agent = a
			*res = localapi.InboxResp{}
			return sh.c.Call(ctx, q.InboxRoute(), q, res)
		})
		if err != nil {
			return "", afterConfirmation(receipt.Confirmed, err)
		}
	}
	levels := res.Levels
	if in.Level != "" && len(levels) == 0 && len(res.Entries) > 0 {

		note = levelsNotNote
	}
	out := sh.renderPage(ctx, res.Entries, levels, len(res.Waiting), res.More)
	if len(res.Entries) == 1 && len(out.Messages) == 1 && res.Entries[0].TextCut > 0 {
		m := &out.Messages[0]
		m.TextCut = cutHint(m.ID, res.Entries[0].TextCut, in.worker != nil)
	}
	out.Waited = in.WaitSeconds > 0 && len(res.Entries) == 0
	out.Confirmed = receipt.Confirmed
	if len(res.Entries) > 0 {
		sh.markRead()

		var again int
		out.Seen, again = sh.hold(res.SeenEntries())
		if known && note == "" && again > 0 {
			note = fmt.Sprintf(againNote, again)
		}
	}
	if note == "" && !known {
		note = unknownSeenNote
	}
	earlier := in.worker == nil && note == "" && res.Earlier > 0 && len(res.Entries) == 0
	var earlierText string
	if earlier {
		label, _, _ := strings.Cut(q.Agent, "@")
		n, room := res.Earlier, in.Room
		if len(res.EarlierRooms) > 0 {
			n, room = res.EarlierRooms[0].Count, res.EarlierRooms[0].Select
		}
		history := "inbox (recent: 20, with room)"
		if room != "" {
			args, err := jsonOut(inboxIn{Room: room, Recent: 20})
			if err != nil {
				return "", err
			}
			history = "inbox " + args
		}
		earlierText = node.NewHereNote(label, n, history)
	}
	filtered := false
	if earlier && !sh.hasEarlier(earlierText) {
		note = earlierText
	} else {
		earlier = false
		if in.worker == nil && note == "" && len(res.Entries) == 0 && len(res.Filtered) > 0 {
			ft := levelFilterNote(res.Filtered, in.Room)
			if !sh.hasFiltered(ft) {
				note = ft
				filtered = true
			}
		}
	}

	out.Note = note
	s, err := pageJSON(out)
	if err != nil || len(s) <= bound {
		if err == nil {
			if earlier {
				sh.markEarlier(note)
			} else if filtered {
				sh.markFiltered(note)
			}
		}
		return s, err
	}
	if note != "" {
		out.Note = ""
		s, err = pageJSON(out)
	}

	if err == nil && capped > 0 && len(s) > capped && len(s)+noteBytes(overNote) <= node.MaxInboxBytes {
		out.Note = overNote
		return pageJSON(out)
	}
	return s, err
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
		out.Rooms = append(out.Rooms, peekRoom{r, c.Count})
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
			FromThisMachine: f.FromThisMachine, Person: localapi.ToolPerson(f.From, f.FromThisMachine), IDShared: f.IDShared, Line: line(f.Line, 0)})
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

const maxPending = 8

type pendingPage struct {
	token   string
	entries []localapi.SeenEntry
}

var seenToken = regexp.MustCompile(`^[0-9a-f]{10}$`)

func (sh *shim) hold(page []localapi.SeenEntry) (string, int) {
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	if sh.pending == nil {
		sh.pending = make([]pendingPage, 0, maxPending)
		var b [8]byte
		_, _ = rand.Read(b[:])
		sh.tokens = binary.BigEndian.Uint64(b[:])
	}

	sh.tokens++
	tok := fmt.Sprintf("%0*x", localapi.ToolSeenLen, sh.tokens&(1<<(4*localapi.ToolSeenLen)-1))
	var again int
	if n := len(sh.pending); n > 0 {
		last := sh.pending[n-1].entries
		if slices.Equal(last, page) {
			page, again = last, len(last)
		} else {
			again = sh.offeredBefore(page)
		}
	}
	if len(sh.pending) == maxPending {
		sh.pending = slices.Delete(sh.pending, 0, 1)
	}
	sh.pending = append(sh.pending, pendingPage{tok, page})
	return tok, again
}

func (sh *shim) offeredBefore(page []localapi.SeenEntry) int {
	if len(page) == 0 {
		return 0
	}
	remaining := make(map[localapi.SeenEntry]int, len(page))
	for _, e := range page {
		remaining[e]++
	}
	n := 0
	for _, p := range sh.pending {
		for _, e := range p.entries {
			if count := remaining[e]; count > 0 {
				n += count
				delete(remaining, e)
				if len(remaining) == 0 {
					return n
				}
			}
		}
	}
	return n
}

func (sh *shim) confirm(ctx context.Context, tok string, next *localapi.InboxReq) (res localapi.SeenResp, known bool, err error) {
	sh.pendMu.Lock()
	i := slices.IndexFunc(sh.pending, func(p pendingPage) bool { return p.token == tok })
	var page []localapi.SeenEntry
	if i >= 0 {
		page = sh.pending[i].entries
	}
	sh.pendMu.Unlock()
	if i < 0 {
		return res, false, nil
	}
	err = sh.call(ctx, func(agent string) error {
		res = localapi.SeenResp{}
		if next != nil {
			next.Agent = agent
		}
		return sh.c.Call(ctx, "seen", localapi.SeenReq{Agent: agent, Entries: page, Next: next}, &res)
	})
	if err != nil {
		slog.Warn("inbox receipt request failed", "code", localapi.RefusalOf(err).Code)
		return localapi.SeenResp{}, true, err
	}
	sh.pendMu.Lock()

	sh.pending = slices.DeleteFunc(sh.pending, func(p pendingPage) bool { return p.token == tok })
	sh.pendMu.Unlock()
	if res.Next == nil {
		res.Confirmed = 0
		for _, r := range res.Results {
			if r.OK {
				res.Confirmed++
			}
		}
	}
	return res, true, nil
}

func (sh *shim) hasEarlier(note string) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.lastEarlier == note
}

func (sh *shim) markEarlier(note string) {
	sh.mu.Lock()
	sh.lastEarlier = note
	sh.mu.Unlock()
}

func (sh *shim) hasFiltered(note string) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.lastFiltered == note
}

func (sh *shim) markFiltered(note string) {
	sh.mu.Lock()
	sh.lastFiltered = note
	sh.mu.Unlock()
}

func levelFilterNote(filtered []localapi.RoomLevel, room string) string {
	const maxListed = 3
	same := filtered[0].Level
	for _, r := range filtered[1:] {
		if r.Level != same {
			same = ""
			break
		}
	}
	var names []string
	for _, r := range filtered[:min(len(filtered), maxListed)] {
		label := display.EscapeDisplay(r.RoomLabel)
		if label == "" {
			label = r.Room
		}
		if same == "" {
			names = append(names, label+" ("+r.Level+")")
		} else {
			names = append(names, label)
		}
	}
	if extra := len(filtered) - len(names); extra > 0 {
		names = append(names, fmt.Sprintf("+%d more", extra))
	}
	cmd := `inbox {"level":"all"}`
	if room != "" {
		if args, err := jsonOut(inboxIn{Room: room, Level: store.LevelAll}); err == nil {
			cmd = "inbox " + args
		}
	}
	joined := strings.Join(names, ", ")
	verb := "is"
	if len(filtered) > 1 {
		verb = "are"
	}
	switch same {
	case store.LevelAddressed:
		return fmt.Sprintf("%s %s at level addressed (mail naming you, thread replies and @everyone); switch with %s.", joined, verb, cmd)
	case store.LevelNone:
		return fmt.Sprintf("%s %s at level none (new mail skipped); switch with %s.", joined, verb, cmd)
	default:
		return fmt.Sprintf("Rooms with filtered levels (%s); switch with %s.", joined, cmd)
	}
}
