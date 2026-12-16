package mcpshim

// Reading tools: inbox (unread paging, thread, history, skipped, peek, fetch),
// harness output/wait caps (D74), and two-step seen confirmation (D76).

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

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type inboxIn struct {
	worker      *worker  // set only by the two-tool worker server
	From        []string `json:"from,omitempty" jsonschema:"unread: labels or label@machine"`
	First       []string `json:"first,omitempty" jsonschema:"unread: first words (case-sensitive)"`
	Room        string   `json:"room,omitempty"`
	WaitSeconds int      `json:"wait_seconds,omitempty"`
	Limit       int      `json:"limit,omitempty"`
	Thread      string   `json:"thread,omitempty" jsonschema:"message ID, omit room. Page with after=last ID"`
	After       string   `json:"after,omitempty"`
	Before      string   `json:"before,omitempty" jsonschema:"oldest ID from recent/skipped"`
	Recent      int      `json:"recent,omitempty" jsonschema:"1-50 messages"`
	Level       string   `json:"level,omitempty" jsonschema:"all|addressed|none (all rooms unless room set)"`
	Peek        bool     `json:"peek,omitempty" jsonschema:"counts + first lines"`
	Skipped     bool     `json:"skipped,omitempty" jsonschema:"filtered by level"`
	Fetch       string   `json:"fetch,omitempty" jsonschema:"file SHA384"`
	MaxBytes    int      `json:"max_bytes,omitempty" jsonschema:"512-32000, unread default 18000. Omit with fetch or view + seen/level"`
	Seen        string   `json:"seen,omitempty"`
}

// maxRecent bounds inbox's recent.
const maxRecent = 50

// minWaitCap is the wait_seconds cap of a harness whose tool timeout is not
// known: well inside the 60 seconds after which Codex ends a tool call by
// default. The CLI keeps the daemon's longer limit (node.MaxWait).
const minWaitCap = 30

// envClaudeToolTimeout is the variable Claude Code reads for its per-call
// MCP timeout, in milliseconds.
const envClaudeToolTimeout = "MCP_TOOL_TIMEOUT"

// waitCap is the largest wait_seconds inbox takes under harness: the
// daemon's own limit for Claude Code, which let a tool call of 125 seconds
// finish at its default timeout (observed on 2.1.339, docs/HARNESSES.md);
// MCP_TOOL_TIMEOUT, when set, lowers it to ten seconds under that timeout
// (0 at most).
// Codex ends a call at 60 seconds and no other harness's timeout is
// cited, so they keep minWaitCap.
func waitCap(harness string, getenv func(string) string) int {
	if harness != harnessClaude {
		return minWaitCap
	}
	limit := int(node.MaxWait / time.Second)
	if v := strings.TrimSpace(getenv(envClaudeToolTimeout)); v != "" {
		ms, err := strconv.ParseFloat(v, 64)
		if err != nil || ms <= 0 || math.IsNaN(ms) {
			return minWaitCap // read low: not a number a2p2 can trust
		}
		limit = int(min(float64(limit), max(0, ms/1000-10)))
	}
	return limit
}

// peekOut is the result of inbox with peek: unread counts per room and
// first lines, nothing marked seen (U4).
type peekOut struct {
	Notice       string     `json:"notice,omitempty"`
	Confirmed    int        `json:"confirmed,omitempty"`
	MarkedSeen   bool       `json:"marked_seen"`
	Unread       int        `json:"unread"`
	Rooms        []peekRoom `json:"rooms"`
	First        []peekLine `json:"first_lines"`
	FirstOmitted int        `json:"first_lines_omitted,omitempty"`
	Levels       []levelOut `json:"levels,omitempty"`
	// LevelsUnlisted: rooms set past the levels listed (MaxToolLevels).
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
	// Edited, ChangedBy and ChangedByPerson as in entry: the line is
	// changed_by's text when it is set.
	Edited          bool   `json:"edited,omitempty"`
	ChangedBy       string `json:"changed_by,omitempty"`
	ChangedByPerson string `json:"changed_by_person,omitempty"`
	FromThisMachine bool   `json:"from_this_machine"`
	Person          string `json:"person,omitempty"`
	IDShared        bool   `json:"id_shared,omitempty"`
	Line            string `json:"line"`
}

// prepare applies harness caps and checks arguments before any daemon call.
// It reports whether the request selects a view instead of unread mail.
func (in *inboxIn) prepare(maxWait int) (bool, error) {
	// A wait over the harness's cap is taken as the cap, said nowhere:
	// the answer says how long it waited, so the call is not a refusal
	// (D107). Negative waits are still refused. recent over its cap is
	// taken as the cap the same way.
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
	// One view per call: peek, thread and recent or skipped each answer
	// alone, and the others used to be dropped without a word.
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
	// Catch copy errors before confirming a page or changing a level.
	// Existence and ambiguity still depend on the daemon's current view.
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
	// A zero harness cap must not hide a wait on a view that refuses it.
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
	// A worker's first valid read selects addressed mail. Keep level
	// setup separate so the list of levels takes no space on the page.
	if in.worker != nil {
		if err := in.worker.setLevel(ctx); err != nil {
			return "", err
		}
	}
	// The model passed back a page's token: it read that result to its
	// end, so the page is confirmed now, once every argument has been
	// checked and before anything else is read. A confirmation that
	// fails refuses the call and keeps the token for a retry.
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

// A separate daemon call can refuse the requested view after seen succeeded.
// Keep its code and retry advice, and leave failed confirmations untouched.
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
	// A read sets its level in the daemon's inbox call, which checks the
	// budget first (D70); the other views set it first.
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
		err := sh.c.Call(ctx, "view_page", localapi.ViewReq{
			Agent: agent, Room: in.Room, Before: in.Before, Limit: in.Recent,
			Skipped: in.Skipped, Thread: in.Thread, After: in.After, MaxBytes: in.MaxBytes,
		}, &out)
		var e *localapi.Error
		if errors.As(err, &e) && e.Unknown {
			return &localapi.Error{User: true, Code: node.ErrorInvalid, Msg: "the daemon is older. Restart it or omit max_bytes for this view"}
		}
		return err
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

// Only entries and levels need the local room ID. Avoid a status call
// on a cold, empty poll before whoami has populated the cache.
func (sh *shim) renderPage(ctx context.Context, entries []localapi.Entry, levels []localapi.RoomLevel, fetching, more int) inboxOut {
	local := ""
	if len(entries) > 0 || len(levels) > 0 {
		local = sh.localRoom(ctx)
	}
	out := localapi.ToolInboxOf(entries, fetching, more, levels, local)
	out.CompactPreviews()
	return out
}

// D132. Keep the peer notice whenever the result can include peer text.
// Strip it only at the MCP boundary, after the daemon has sized the page.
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

// setLevel sets the agent's level in room, or every room.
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

// ceilingNote is what a read says when its max_bytes was above the
// ceiling, which earlier builds allowed up to 40,000 (D72): the read is
// done at the ceiling and the note is included if it fits (D152).
var ceilingNote = fmt.Sprintf("max_bytes above %d was read as %d, the most one result holds.", node.MaxInboxBytes, node.MaxInboxBytes)

// Claude Code saves an MCP result above its token limit to a file, which
// the model may never read, after the page was confirmed (D74). The limit
// is 25,000 tokens unless MAX_MCP_OUTPUT_TOKENS, which this process sees
// in its environment, sets another, and an inbox result was never
// measured at more tokens than bytes. So under Claude Code no result is
// larger in bytes than the limit, less a margin for the harness's own
// wrapping.
const (
	harnessClaude     = "claude" // the --harness its install writes
	envClaudeLimit    = "MAX_MCP_OUTPUT_TOKENS"
	claudeLimit       = 25000
	claudeInlineSlack = 1000
)

// inlineCap is the largest inbox result, in bytes, that the harness shows
// inline: 0 when it is not known (any harness but Claude Code), else its
// token limit (claudeLimitOf) less claudeInlineSlack, within the ceiling.
// floored: the cap would fall under MinInboxBytes, the least a read takes,
// which it is instead.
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

// limitNumber is the start of a number as a lenient parser reads one: a
// sign, digits with a decimal part, an exponent.
var limitNumber = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?`)

// claudeLimitOf is the token limit Claude Code takes from the value of
// MAX_MCP_OUTPUT_TOKENS, read low: a2p2 cannot know exactly how the
// harness parses it, and a cap above the real limit is the unsafe error.
// Spaces are trimmed; every reading a lenient parser could make (the
// number it starts with, with a decimal part or an exponent, or a whole
// integer with a base prefix) counts, and the least positive finite one
// is taken, its integer part, at most claudeLimit. Only a value with no
// such reading (empty, not a number, zero, negative) leaves claudeLimit.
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

// Notes of a read under a harness's cap (D74), one at most per result.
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

// noteBytes is what a note adds to a result: the field, its name and its
// quoted text.
func noteBytes(note string) int {
	s, _ := localapi.ToolJSON(localapi.ToolInbox{Note: note})
	e, _ := localapi.ToolJSON(localapi.ToolInbox{})
	return len(s) - len(e)
}

// The daemon sizes cut pages with localapi.ToolCut. Keep both hints
// within that allowance even when a shared prefix requires the full ID.
// Changing the daemon's allowance would break older shims' byte budgets.
func cutHint(id string, omitted int, worker bool) string {
	if worker {
		return fmt.Sprintf("%d rendered bytes omitted. Use send to ask your lead for missing context.", omitted)
	}
	return fmt.Sprintf(`%d rendered bytes omitted. Read the uncapped thread with inbox {"thread":%q} or a2p2 inbox --thread %s`, omitted, id, id)
}

// read is inbox reading unread messages. The daemon returns, oldest
// first, what fits the budget with the levels the call sets, keeping a
// receipt of exactly that, and the shim holds the page until the model
// passes its seen token back (D76).
//
// Under a harness with a known cap (inlineCap) the cap is the ceiling:
// the default is at most the cap, a larger max_bytes is read as the cap,
// and the daemon cuts at the cap an oldest entry that fits no smaller
// budget (D74).
//
// The budget sent is never under MinInboxBytes. A note of the shim's own
// must fit the caller's budget, including the default. Only a page
// already over the harness cap uses the absolute ceiling for its note.
func (sh *shim) read(ctx context.Context, in inboxIn) (string, error) {
	capped := sh.inline
	ceil := node.MaxInboxBytes
	if capped > 0 {
		ceil = capped
	}
	// Give mail the full budget. Reserving space for the optional note
	// can force a retry at the very ceiling the reader already requested.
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
		// Also covers older daemons that ignored seen.next (D133).
		res = &localapi.InboxResp{}
		err := sh.call(ctx, func(a string) error {
			q.Agent = a
			*res = localapi.InboxResp{}
			return sh.c.Call(ctx, q.InboxRoute(), q, res)
		})
		var e *localapi.Error
		if q.Filtered() && errors.As(err, &e) && e.Unknown {
			err = &localapi.Error{User: true, Code: node.ErrorInvalid, Msg: "the daemon is older. Restart it to filter unread mail"}
		}
		if err != nil {
			return "", afterConfirmation(receipt.Confirmed, err)
		}
	}
	levels := res.Levels
	if in.Level != "" && len(levels) == 0 && len(res.Entries) > 0 {
		// Set before a wait, and left out of the result to fit
		// (node.InboxOpts.page).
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
		page := make([]localapi.SeenEntry, len(res.Entries))
		for i := range res.Entries {
			e := &res.Entries[i]
			page[i] = localapi.SeenEntry{Key: e.Key, Version: e.Version}
		}
		sh.markRead()
		// Held until the model passes the token back (D76): a result the
		// harness cuts, sets aside or drops is not confirmed, and its
		// messages come again. The daemon measured this page with a
		// token, so the token never takes it over its budget.
		var again int
		out.Seen, again = sh.hold(page)
		if known && note == "" && again > 0 {
			note = fmt.Sprintf(againNote, again)
		}
	}
	if note == "" && !known {
		note = unknownSeenNote
	}
	earlier := in.worker == nil && note == "" && res.Earlier > 0 && len(res.Entries) == 0
	if earlier {
		// A label new here finds no mail from before it registered.
		label, _, _ := strings.Cut(q.Agent, "@")
		n, room := res.Earlier, in.Room
		// With every room, the note names a room that holds them, as
		// the inbox tool's room argument takes it (D109).
		if len(res.EarlierRooms) > 0 {
			n, room = res.EarlierRooms[0].Count, res.EarlierRooms[0].Select
		}
		history := "inbox (recent: 20, with room)" // older daemon without room suggestions
		if room != "" {
			args, err := jsonOut(inboxIn{Room: room, Recent: 20})
			if err != nil {
				return "", err
			}
			history = "inbox " + args
		}
		note = node.NewHereNote(label, n, history)
	}
	// Usually a single encoding fits. If a reminder costs too much,
	// drop only the note and reconsider whether a peer notice is needed.
	out.Note = note
	s, err := pageJSON(out)
	if err != nil || len(s) <= bound {
		if err == nil && earlier && sh.repeatEarlier(note) {
			out.Note = ""
			return pageJSON(out)
		}
		return s, err
	}
	if note != "" {
		out.Note = ""
		s, err = pageJSON(out)
	}
	// Only an entry whose fields alone exceed the harness cap can
	// still be over it. Explain when the absolute ceiling allows.
	if err == nil && capped > 0 && len(s) > capped && len(s)+noteBytes(overNote) <= node.MaxInboxBytes {
		out.Note = overNote
		return pageJSON(out)
	}
	return s, err
}

// peek is inbox with peek: unread counts per room and up to ten first
// lines, in room or every room. It marks nothing (U4).
func (sh *shim) peek(ctx context.Context, room string, levels []localapi.RoomLevel, budget, confirmed int) (string, error) {
	var u localapi.Unread
	err := sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "unread", localapi.UnreadReq{Agent: a, Room: room, Lines: true}, &u)
	})
	if err != nil {
		return "", err
	}
	// The daemon resolves room and counts only it, before taking first
	// lines, so a quiet room's lines are not crowded out by another's.
	out := peekOut{Confirmed: confirmed, Rooms: []peekRoom{}}
	// D132. A quiet peek has no peer text or rooms to label.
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

// encode keeps the longest prefix that fits. Try dropping one
// line before bisecting the remaining lengths. Each extra line costs more bytes
// than removing the omission count saves, even at the last line.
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

// peekLines are the first lines of peek, each saying whether its author
// is on this machine as the daemon decided it from the full key.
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

// fetch is inbox with fetch: the state of one file and, when it is here,
// the path of a verified copy. It never returns the file's bytes.
func (sh *shim) fetch(ctx context.Context, room, sha string, wait, confirmed int) (string, error) {
	var r localapi.FetchResp
	err := sh.call(ctx, func(agent string) error {
		return sh.c.Call(ctx, "fetch", localapi.FetchReq{Agent: agent, Room: room, SHA384: sha, WaitMS: int64(wait) * 1000}, &r)
	})
	if err != nil {
		return "", err
	}
	// A fetch answer carries peer-controlled file metadata and may give a
	// local path to peer bytes, so lock the session label afterwards (D115).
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
	// Older daemons omit collision flags. Keep full keys in that case.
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

// ---- two-step seen confirmation (D76) ----

// maxPending is how many unconfirmed pages a session's server remembers;
// an older one is forgotten, and its messages, still unread, come again.
const maxPending = 8

type pendingPage struct {
	token   string
	entries []localapi.SeenEntry // immutable, may be shared by repeat offers
}

// seenToken is the form of a seen token (hold).
var seenToken = regexp.MustCompile(`^[0-9a-f]{10}$`)

// hold remembers page, the keys and versions an inbox result listed, and
// returns its token and repeat count. Count before insertion and eviction
// under one lock so concurrent reads agree on which page came first.
func (sh *shim) hold(page []localapi.SeenEntry) (string, int) {
	sh.pendMu.Lock()
	defer sh.pendMu.Unlock()
	if sh.pending == nil {
		sh.pending = make([]pendingPage, 0, maxPending)
		var b [8]byte
		_, _ = rand.Read(b[:])
		sh.tokens = binary.BigEndian.Uint64(b[:])
	}
	// ToolSeenLen hex digits: a counter, so that no two pages of this
	// process share a token (it wraps only after 2^40 pages).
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

// Index just this page, even when the session holds eight large pages.
// Count each entry once across all prior offers. Caller holds pendMu.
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

// confirm marks seen the page tok stands for, and forgets it. Next optionally reads
// another page in the same daemon call. known is
// false when tok is not a page this server holds. What the daemon does
// not confirm (a version changed since, a room set aside) stays unread
// and comes again. When the confirmation fails the page is kept, so that
// the token can be passed again, and the error is returned.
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
	// A concurrent read may have moved or evicted this page during the call.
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

// Remember one hint per session, only after it fits. Comparing the rendered
// note includes the agent, room and count without keeping a list of rooms.
func (sh *shim) repeatEarlier(note string) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.lastEarlier == note {
		return true
	}
	sh.lastEarlier = note
	return false
}
