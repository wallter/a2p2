package harness

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// entry is what a2p2 writes into the array of event, and its command.
func (h *hookFile) entry(name, event string, o Options) (cmd string, entry any) {
	cmd = hookCmd(name, event, o)
	obj := map[string]any{"type": "command", "command": cmd, "timeout": 5}
	if slices.Contains(h.spec.wake, event) {
		cmd = wakeExec + hookCmd(name, WakeEvent, o)
		obj = map[string]any{"type": "command", "command": cmd, "timeout": wakeHookSeconds, "asyncRewake": true}
		switch name {
		case "codex":
			delete(obj, "asyncRewake")
			obj["async"] = true
		case "agy": // its hooks block, and the first one starts the wait
			cmd = hookCmd(name, StoppedEvent, o)
			obj = map[string]any{"type": "command", "command": cmd, "timeout": 5}
		}
	}
	if h.spec.nested {
		return cmd, map[string]any{"hooks": []any{obj}}
	}
	return cmd, obj
}

// preview shows a dry run the entries and says what they do.
func (h *hookFile) preview(name string, events []string, o Options) []string {
	var lines []string
	for _, event := range events {
		_, entry := h.entry(name, event, o)
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(entry)
		lines = append(lines, "  "+event+": "+strings.TrimSpace(b.String()))
	}
	does := "The " + h.spec.first + " hook tells the agent of unread mail when a turn starts."
	if len(h.spec.wake) > 0 {
		does += " The wake hook waits while the session is idle and starts a turn when mail arrives (\"wake\": \"off\" in a2p2's config.json turns that off)."
	}
	return append(lines, does)
}

func quoteAll(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = quote(w)
	}
	return strings.Join(q, " ")
}
