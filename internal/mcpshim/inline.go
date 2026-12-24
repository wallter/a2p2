// How large a result each harness shows inline, and the notes that say what a
// page had to leave out.

package mcpshim

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

var ceilingNote = fmt.Sprintf("max_bytes above %d was read as %d, the most one result holds.", node.MaxInboxBytes, node.MaxInboxBytes)

const (
	harnessClaude     = "claude"
	harnessAgy        = "agy"
	envClaudeLimit    = "MAX_MCP_OUTPUT_TOKENS"
	claudeLimit       = 25000
	claudeInlineSlack = 1000
)

func inlineCap(harness string, getenv func(string) string) (cap int, floored bool) {
	if harness == harnessAgy {
		return node.AgentPageBytes(harness), false
	}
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
	floorNote     = "MAX_MCP_OUTPUT_TOKENS is below one page: read at 512 bytes, the least."
	overNote      = "This result is larger than this harness shows inline: one entry's fields besides its text pass it, so it came alone without its text. If it was saved to a file, read the file."
	levelsNotNote = "The level was set; the rooms set are not listed, to fit."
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
	return fmt.Sprintf(`%d rendered bytes omitted. It stays unread until you read it whole with inbox {"thread":%q}`, omitted, id)
}
