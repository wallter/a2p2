package harness

import (
	"encoding/json"
	"strings"

	"github.com/wallter/a2p2/internal/prompts"
)

// promptEvent names the hook that waits while Claude Code asks its person for a
// permission, so that the person can answer from elsewhere (D234). Claude Code
// shows its dialog meanwhile, and the first answer counts.
const promptEvent = "PermissionRequest"

// promptAnswer is what the hook prints for a person's answer; empty for none,
// after which Claude Code goes on as if there were no hook. It never gives a rule
// or another input.
func promptAnswer(v prompts.Verdict) string {
	switch v {
	case prompts.Once:
		return `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`
	case prompts.Deny:
		return `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"The person denied this."}}}`
	}
	return ""
}

// permissionInput is what Claude Code tells the hook (seen in 2.1.358).
type permissionInput struct {
	Session    string          `json:"session_id"`
	Transcript string          `json:"transcript_path"`
	Folder     string          `json:"cwd"`
	Tool       string          `json:"tool_name"`
	Input      json.RawMessage `json:"tool_input"`
	SubAgent   string          `json:"agent_id"`
}

// canAsk reports whether a hook of the file can wait for an answer.
func (h *hookFile) canAsk(k claudeHook) bool {
	return k.Type == "command" && k.Timeout == waitHookSeconds && strings.HasSuffix(k.Command, " "+promptEvent)
}
