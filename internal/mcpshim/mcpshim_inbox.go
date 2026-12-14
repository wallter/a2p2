package mcpshim

// inbox: the unread of the agent's rooms, paged, with the wait reasons
// and the peek shapes beside it.

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type inboxIn struct {
	Room        string `json:"room,omitempty"`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"wait if empty or fetch pending"`
	Limit       int    `json:"limit,omitempty"`
	Thread      string `json:"thread,omitempty" jsonschema:"message id: its thread or replies under it"`
	After       string `json:"after,omitempty" jsonschema:"with thread: only what follows"`
	Before      string `json:"before,omitempty" jsonschema:"with recent/skipped: only older"`
	Recent      int    `json:"recent,omitempty" jsonschema:"1-50: history (or skipped)"`
	Level       string `json:"level,omitempty" jsonschema:"all, addressed (to you or @everyone), none; no room: all rooms"`
	Peek        bool   `json:"peek,omitempty" jsonschema:"counts and first lines"`
	Skipped     bool   `json:"skipped,omitempty" jsonschema:"what your level kept out"`
	Fetch       string `json:"fetch,omitempty" jsonschema:"file sha384: download, verified"`
	MaxBytes    int    `json:"max_bytes,omitempty" jsonschema:"unread only: 512-32000 (default 18000)"`
	Seen        string `json:"seen,omitempty"`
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
	Notice     string     `json:"notice"`
	MarkedSeen bool       `json:"marked_seen"`
	Unread     int        `json:"unread"`
	Rooms      []peekRoom `json:"rooms"`
	First      []peekLine `json:"first_lines"`
	Levels     []levelOut `json:"levels,omitempty"`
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

func (sh *shim) inbox(ctx context.Context, in inboxIn) (string, error) {
	// A wait over the harness's cap is taken as the cap, said nowhere:
	// the answer says how long it waited, so the call is not a refusal
	// (D107). Negative waits are still refused. recent over its cap is
	// taken as the cap the same way.
	if in.WaitSeconds < 0 {
		return "", inputError(fmt.Sprintf("wait_seconds must be between 0 and %d", sh.maxWait))
	}
	if in.WaitSeconds > sh.maxWait {
		in.WaitSeconds = sh.maxWait
	}
	if in.Limit < 0 {
		return "", inputError("limit must not be negative")
	}
	if in.Recent < 0 {
		return "", inputError("recent must be between 0 and 50")
	}
	if in.Recent > maxRecent {
		in.Recent = maxRecent
	}
	if in.After != "" && in.Thread == "" {
		return "", inputError("after goes with thread: the id of the last message you read in that thread")
	}
	if in.Before != "" && in.Recent == 0 && !in.Skipped {
		return "", inputError("before goes with recent or skipped: the id of the oldest message you read there")
	}
	if in.Level != "" && in.Level != store.LevelAll && in.Level != store.LevelAddressed && in.Level != store.LevelNone {
		return "", inputError("level is all, addressed or none")
	}
	if in.MaxBytes != 0 && in.MaxBytes < node.MinInboxBytes {
		return "", inputError(fmt.Sprintf("max_bytes must be between %d and %d, or 0 (or left out) for the default, %d", node.MinInboxBytes, node.MaxInboxBytes, node.DefaultInboxBytes))
	}
	if in.MaxBytes != 0 && (in.Fetch != "" || in.Peek || in.Thread != "" || in.Recent > 0 || in.Skipped) {
		// They mark nothing seen, so a result a harness cuts loses nothing:
		// read again with a smaller recent, or with after or before.
		return "", inputError("max_bytes goes with reading unread messages only: peek, recent, skipped, thread and fetch mark nothing seen and do not take it")
	}
	if in.Seen != "" && !seenToken.MatchString(in.Seen) {
		return "", inputError("seen is the seen of an earlier inbox result, as it was given")
	}
	if in.Fetch != "" && (in.Thread != "" || in.Recent > 0 || in.Skipped || in.Peek || in.Level != "") {
		return "", inputError("fetch goes alone, or with room and wait_seconds")
	}
	// One view per call: peek, thread and recent or skipped each answer
	// alone, and the others used to be dropped without a word.
	history := in.Recent > 0 || in.Skipped
	if n := btoi(in.Peek) + btoi(in.Thread != "") + btoi(history); n > 1 {
		return "", inputError("peek, thread and recent or skipped are separate views: ask for one in a call (recent with skipped is one view)")
	}
	if in.Fetch == "" && (in.Peek || in.Thread != "" || history) && (in.Limit > 0 || in.WaitSeconds > 0) {
		return "", inputError("limit and wait_seconds go with reading unread messages only: peek, thread, recent and skipped answer at once (recent is their count)")
	}
	if in.Fetch != "" && in.Limit > 0 {
		return "", inputError("fetch goes alone, or with room and wait_seconds")
	}
	// The model passed back a page's token: it read that result to its
	// end, so the page is confirmed now, once every argument has been
	// checked and before anything else is read. A confirmation that
	// fails refuses the call and keeps the token for a retry.
	unknown, confirmed := false, 0
	if in.Seen != "" {
		n, known, err := sh.confirm(ctx, in.Seen)
		if err != nil {
			return "", err
		}
		unknown, confirmed = !known, n
	}
	if in.Fetch != "" {
		return sh.fetch(ctx, in.Room, in.Fetch, in.WaitSeconds)
	}
	// A read sets its level in the daemon's inbox call, which checks the
	// budget first (D70); the other views set it first.
	reading := !in.Peek && in.Thread == "" && in.Recent == 0 && !in.Skipped
	var levels []localapi.RoomLevel
	if in.Level != "" && !reading {
		var err error
		if levels, err = sh.setLevel(ctx, in.Room, in.Level); err != nil {
			return "", err
		}
	}
	if in.Peek {
		return sh.peek(ctx, in.Room, levels)
	}
	if !reading {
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
		local := sh.localRoom(ctx)
		out := view(es.Entries, local)
		out.Levels, out.LevelsUnlisted = localapi.ToolLevels(levels, local)
		out.Confirmed = confirmed
		return jsonOut(out)
	}
	return sh.read(ctx, in, unknown, confirmed)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
