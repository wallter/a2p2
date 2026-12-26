package mcpshim

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type inboxIn struct {
	worker      *worker
	From        []string `json:"from,omitempty" jsonschema:"unread: labels or label@machine"`
	Room        string   `json:"room,omitempty"`
	WaitSeconds int      `json:"wait_seconds,omitempty"`
	Thread      string   `json:"thread,omitempty" jsonschema:"message ID, omit room; its note pages the rest"`
	After       string   `json:"after,omitempty"`
	Before      string   `json:"before,omitempty" jsonschema:"oldest ID from recent/skipped"`
	Recent      int      `json:"recent,omitempty" jsonschema:"1-50 messages"`
	Peek        bool     `json:"peek,omitempty" jsonschema:"counts + first lines"`
	Skipped     bool     `json:"skipped,omitempty" jsonschema:"filtered by level"`
	Fetch       string   `json:"fetch,omitempty" jsonschema:"file SHA384"`
	MaxBytes    int      `json:"-"` // a worker's own page size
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
	if in.MaxBytes != 0 && in.MaxBytes < node.MinInboxBytes {
		return false, inputError(fmt.Sprintf("omit max_bytes or set it to 0 or at least %d", node.MinInboxBytes))
	}
	history := in.Recent > 0 || in.Skipped
	if n := btoi(in.Peek) + btoi(in.Thread != "") + btoi(history); n > 1 {
		return false, inputError("peek, thread and recent or skipped are separate views: ask for one in a call (recent with skipped is one view)")
	}
	if in.Thread != "" && in.Room != "" {
		return false, inputError("the thread ID selects the room. Read with thread alone")
	}
	viewOnly := in.Peek || in.Thread != "" || history
	if in.From != nil {
		if viewOnly || in.Fetch != "" {
			return false, inputError("from filters unread messages only")
		}
		if len(in.From) == 0 {
			return false, inputError("omit an empty from list")
		}
		if err := node.CheckInboxFilters(in.From, nil); err != nil {
			return false, inputError(err.Error())
		}
	}
	if viewOnly && in.WaitSeconds > 0 {
		switch {
		case in.Thread != "":
			return false, inputError("omit wait_seconds with thread. To wait for new mail, call inbox without thread")
		case in.Peek:
			return false, inputError("omit wait_seconds with peek. It returns counts and first lines immediately")
		default:
			return false, inputError("omit wait_seconds for history. Recent and skipped messages return immediately")
		}
	}

	if in.Fetch != "" {
		if viewOnly {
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
	in.WaitSeconds = min(in.WaitSeconds, maxWait)
	return viewOnly, nil
}

func (sh *shim) inbox(ctx context.Context, in inboxIn) (string, error) {
	viewOnly, err := in.prepare(sh.maxWait)
	if err != nil {
		return "", err
	}
	if in.worker != nil {
		if err := in.worker.setLevel(ctx); err != nil {
			return "", err
		}
	}

	if !viewOnly && in.Fetch == "" {
		return sh.read(ctx, in)
	}
	switch {
	case in.Fetch != "":
		return sh.fetch(ctx, in.Room, in.Fetch, in.WaitSeconds)
	case in.Peek:
		return sh.peek(ctx, in.Room)
	// after alone on a thread reads all that follows, as it always has.
	case in.After != "" && in.Before == "":
		return sh.view(ctx, in)
	}
	return sh.viewPage(ctx, in)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (sh *shim) setLevel(ctx context.Context, room, level string) error {
	return sh.call(ctx, func(a string) error {
		return sh.c.Call(ctx, "level", localapi.LevelReq{Agent: a, Room: room, Level: level}, nil)
	})
}
