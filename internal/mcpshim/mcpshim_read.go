package mcpshim

// read: the inbox reading itself, the levels a read sets, and the
// harness caps the result is written under (D74).

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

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
// done at the ceiling, less the note's own bytes, rather than refused.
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
	unknownSeenNote = "The seen passed is not one this server gave (it may have restarted): what it stood for is still unread and comes again."
	againNote       = "%d of these came before and were not confirmed: pass seen to confirm."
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
// is added only when the result with it still fits its bound (the cap or
// ceiling, or the ceiling for a result already over the cap): the bound
// matters more than the explanation.
func (sh *shim) read(ctx context.Context, in inboxIn, unknown bool, confirmed int) (string, error) {
	capped := sh.inline
	ceil, ceilNote := node.MaxInboxBytes, ceilingNote
	if capped > 0 {
		ceil, ceilNote = capped, capNote(capped)
	}
	budget, note := in.MaxBytes, ""
	switch {
	case capped > 0 && sh.floored:
		budget, note = node.MinInboxBytes, floorNote
	case budget == 0:
		budget = min(node.DefaultInboxBytes, ceil)
	case budget > ceil:
		// The note is not measured by the daemon, so its bytes come out
		// of the budget, never below the floor.
		budget, note = max(ceil-noteBytes(ceilNote), node.MinInboxBytes), ceilNote
	}
	var res localapi.InboxResp
	var asAgent string
	err := sh.call(ctx, func(a string) error {
		asAgent = a
		return sh.c.Call(ctx, "inbox", localapi.InboxReq{Agent: a, Room: in.Room, Limit: in.Limit, WaitMS: int64(in.WaitSeconds) * 1000,
			MaxBytes: budget, Level: in.Level, Ceiling: capped}, &res)
	})
	if err != nil {
		return "", err
	}
	levels := res.Levels
	if in.Level != "" && len(levels) == 0 && len(res.Entries) > 0 {
		// Set before a wait, and left out of the result to fit
		// (node.InboxOpts.page).
		note = levelsNotNote
	}
	out := localapi.ToolInboxOf(res.Entries, len(res.Waiting), res.More, levels, sh.localRoom(ctx))
	out.Waited = in.WaitSeconds > 0 && len(res.Entries) == 0
	out.Confirmed = confirmed
	var page []localapi.SeenEntry
	for _, e := range res.Entries {
		page = append(page, localapi.SeenEntry{Key: e.Key, Version: e.Version})
	}
	if len(page) > 0 {
		// Held until the model passes the token back (D76): a result the
		// harness cuts, sets aside or drops is not confirmed, and its
		// messages come again. The daemon measured this page with a
		// token, so the token never takes it over its budget.
		again := sh.offeredBefore(page)
		out.Seen = sh.hold(page)
		switch {
		case note != "":
		case unknown:
			note = unknownSeenNote
		case again > 0:
			note = fmt.Sprintf(againNote, again)
		}
	}
	if note == "" && unknown {
		note = unknownSeenNote
	}
	if note == "" && res.Earlier > 0 && len(res.Entries) == 0 {
		// A label new here finds no mail from before it registered.
		label, _, _ := strings.Cut(asAgent, "@")
		n, room := res.Earlier, roomArg(in.Room)
		// With every room, the note names a room that holds them, as
		// the inbox tool's room argument takes it (D109).
		if len(res.EarlierRooms) > 0 {
			n, room = res.EarlierRooms[0].Count, ", room: "+strconv.Quote(res.EarlierRooms[0].Select)
		}
		note = node.NewHereNote(label, n, "inbox (recent: 20"+room+")")
	}
	s, err := jsonOut(out)
	if err != nil {
		return "", err
	}
	bound := ceil
	if capped > 0 && len(s) > capped {
		// Only an entry whose fields alone pass the cap takes the result
		// over it (node.InboxOpts.Ceiling); say so if it fits.
		bound, note = node.MaxInboxBytes, overNote
	}
	if note == "" || len(s)+noteBytes(note) > bound {
		return s, nil
	}
	out.Note = note
	return jsonOut(out)
}
