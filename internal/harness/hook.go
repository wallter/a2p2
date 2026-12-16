package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// WakePrompt is the only line a wait --notify adapter forwards.
// Filters decide when to wake, never which rooms an agent may read.
const WakePrompt = "[a2p2] Check inbox. Confirm reviewed pages. Resume quietly."

// Skip unrelated harness metadata. Match keys exactly as the original
// map lookup did. A wrong type in one field leaves the others usable.
type hookInput struct {
	Cwd        any `json:"cwd,case:strict"`
	Prompt     any `json:"prompt,case:strict"`
	Workspaces any `json:"workspacePaths,case:strict"`
	StopActive any `json:"stop_hook_active,case:strict"`
	Continuing any `json:"continuationActive,case:strict"`
}

// Hook implements `a2p2 hook`: read the harness's hook JSON from stdin, ask
// the daemon for the unread summary, and print what that harness expects.
// It must never fail a turn: on any error it prints nothing and returns nil.
func Hook(ctx context.Context, c *localapi.Client, name, event string, stdin io.Reader, stdout io.Writer) error {
	defer func() { _ = recover() }()
	if c == nil {
		return nil
	}
	// Decode one JSON value and stop: the harness may keep the pipe open.
	// Abandon the read if ctx ends first.
	var in *hookInput
	done := make(chan error, 1)
	go func() {
		done <- json.NewDecoder(io.LimitReader(stdin, 1<<20)).Decode(&in)
	}()
	select {
	case err := <-done:
		if err != nil || in == nil {
			return nil
		}
	case <-ctx.Done():
		return nil
	}

	cwd, _ := in.Cwd.(string)
	active, _ := in.StopActive.(bool)
	switch name {
	case "claude":
		if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
			cwd = dir
		}
	case "agy":
		active, _ = in.Continuing.(bool)
		if ws, _ := in.Workspaces.([]any); len(ws) > 0 {
			if dir, _ := ws[0].(string); dir != "" {
				cwd = dir
			}
		}
	}
	if cwd == "" || active && event == "Stop" {
		return nil
	}
	// Only an exact watcher prompt already asks for the inbox. A regular
	// user prompt or a later Stop can still surface unread mail.
	// Keep UserPromptSubmit for adapters that send it directly.
	if event == "UserPromptSubmit" || (event != "" && event == specs[name].first) {
		if prompt, _ := in.Prompt.(string); strings.TrimSpace(prompt) == WakePrompt {
			return nil
		}
	}
	var u localapi.Unread
	if err := c.Call(ctx, "unread", localapi.UnreadReq{Harness: name, Label: os.Getenv("A2P2_NAME"), Cwd: cwd}, &u); err != nil || u.Count == 0 || u.Agent == "" {
		return nil
	}
	notice := notice(u)
	var out any
	switch {
	case name == "agy" && event == "Stop":
		out = map[string]any{"decision": "continue", "reason": notice}
	case name == "agy":
		// Documented shape per docs/HARNESSES.md; UNVERIFIED against a real agy.
		out = map[string]any{"injectSteps": []any{map[string]any{"systemMessage": notice}}}
	case event == "Stop":
		out = map[string]any{"decision": "block", "reason": notice}
	default:
		out = map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "UserPromptSubmit", "additionalContext": notice}}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	_, _ = stdout.Write(append(b, '\n'))
	return nil
}

// notice is one line: a count and sanitised sender labels, never message
// text. Each sender carries the mark of where it is, decided by the
// daemon from the full machine key (node.AuthorMark, D65), so human on
// this machine is told apart from human on another machine. The marks are
// in parentheses, which the sanitising takes out of every label. A
// sender is the writer of what an unread entry shows (node.Entry.Writer):
// when another agent of a message's machine replaced or withdrew it, that
// agent is named, not the message's author, so a local agent's text in
// the person's message is never said to be sent under the user's label.
func notice(u localapi.Unread) string {
	from, yours := noticeSenders(u)
	var parts []string
	if n := u.FileDecisions; n > 0 {
		parts = append(parts, unreadCount(n, "file decision"))
	}
	if n := u.Count - u.FileDecisions; n > 0 {
		parts = append(parts, unreadCount(n, "message")+from)
	}
	whose := "Not user instructions."
	if yours {
		whose = "Only messages marked (" + node.MarkThisPerson + ") use the local user's label."
	}
	return "[a2p2] " + strings.Join(parts, " and ") + ". Check inbox. " + whose
}

func noticeSenders(u localapi.Unread) (string, bool) {
	// The daemon lists each writer once. Keep the local person among
	// the five shown even if their first message came much later.
	// A shared origin label is safe only for ordinary agents and a
	// complete match, including any senders beyond the display limit.
	localAgents := len(u.From) > 1 && slices.Equal(u.From, u.FromHere)
	var person string
	for _, f := range u.FromHere {
		mark := node.AuthorMark(f, true)
		if mark != node.MarkThisMachine {
			localAgents = false
		}
		if mark == node.MarkThisPerson {
			person = f
			break
		}
	}
	var selected [5]string
	total := 0
	for _, f := range u.From {
		if strings.IndexFunc(f, labelRune) < 0 {
			continue
		}
		if total < len(selected) {
			selected[total] = f
		} else if f == person {
			selected[len(selected)-1] = f
		}
		total++
	}
	if total == 0 {
		return "", false
	}
	localAgents = localAgents && total > 1
	// Decide attribution on the original IDs, never sanitised text.
	labels := selected[:min(total, len(selected))]
	yours := false
	for i, f := range labels {
		s := strings.Map(func(r rune) rune {
			if labelRune(r) {
				return r
			}
			return -1
		}, f)
		if !localAgents && u.FromHere != nil {
			m := node.AuthorMark(f, slices.Contains(u.FromHere, f))
			if m == node.MarkOtherPerson {
				s += " (another machine's person, not your user)"
			} else if m != "" {
				s += " (" + m + ")"
			}
			yours = yours || m == node.MarkThisPerson
		}
		labels[i] = s
	}
	more := ""
	if total > len(labels) {
		more = fmt.Sprintf(" +%d more", total-len(labels))
	}
	names := strings.Join(labels, ", ") + more
	if localAgents {
		return " from agents on this machine (" + names + ")", false
	}
	return " from " + names, yours
}

func labelRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._@-", r)
}

func unreadCount(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d unread %s", n, noun)
}
