package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
)

// WakePrompt is all that a wake puts into a session, whatever the harness. No
// other place holds the text; the prompt hook knows such a turn by it.
const WakePrompt = "[a2p2] Check your mail: call the a2p2 inbox tool."

type hookInput struct {
	Cwd        any `json:"cwd,case:strict"`
	Prompt     any `json:"prompt,case:strict"`
	Workspaces any `json:"workspacePaths,case:strict"`
	StopActive any `json:"stop_hook_active,case:strict"`
	Continuing any `json:"continuationActive,case:strict"`
	Mode       any `json:"permission_mode,case:strict"`
	Invocation any `json:"invocationNum,case:strict"`
	LastInput  any `json:"lastUserInput,case:strict"`
	Transcript any `json:"transcript_path,case:strict"`
	Session    any `json:"session_id,case:strict"`
	Chat       any `json:"conversationId,case:strict"` // agy's session_id
}

// turnStart reports whether agy's invocationNum is that of a turn's first model
// call. PreInvocation runs before every call. agy 1.6.1 sends the 0; an absent
// field counts as 0 too.
func turnStart(n any) bool { return n == nil || n == 0.0 || n == "0" }

// HookWith prints the unread notice or, for WakeEvent, the agent whose mail
// the hook is to wait for, if any. wake is the config key of that name. Only
// for WakeEvent does it return an error, that of the call to the daemon.
func HookWith(ctx context.Context, c *localapi.Client, name, event, label string, wake daemon.Wake, stdin io.Reader, stdout io.Writer) error {
	defer func() { _ = recover() }()
	if c == nil {
		return nil
	}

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
	session, _ := in.Session.(string)
	active, _ := in.StopActive.(bool)
	switch name {
	case "claude":
		if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
			cwd = dir
		}
	case "agy":
		active, _ = in.Continuing.(bool)
		session, _ = in.Chat.(string)
		if ws, _ := in.Workspaces.([]any); len(ws) > 0 {
			if dir, _ := ws[0].(string); dir != "" {
				cwd = dir
			}
		}
	}
	if label == "" {
		label = os.Getenv("A2P2_NAME")
	}
	if cwd == "" && label == "" || active && event == "Stop" {
		return nil
	}
	if name == "agy" && event == "PreInvocation" && !turnStart(in.Invocation) {
		return nil
	}

	if event == "UserPromptSubmit" || (event != "" && event == specs[name].first) {
		said := in.Prompt
		if name == "agy" && event == "PreInvocation" {
			said = in.LastInput
		}
		prompt, _ := said.(string)
		if strings.TrimSpace(prompt) == WakePrompt {
			return nil
		}
		if name == "claude" && strings.HasPrefix(prompt, hookTurn) && strings.Contains(prompt, WakePrompt) {
			if why := refuseWake(in, wake); why != "" {
				_ = json.NewEncoder(stdout).Encode(map[string]string{"decision": "block", "reason": why})
			}
			return nil
		}
	}
	if mode, _ := in.Mode.(string); event == WakeEvent && !Wakes(name, wake, mode) {
		return nil
	}
	var u localapi.Unread
	err := c.Call(ctx, "unread", localapi.UnreadReq{Harness: name, Label: label, Cwd: cwd,
		Session: SessionOf(name, session, os.Getenv), Tell: event != WakeEvent}, &u)
	if event == WakeEvent {
		if err == nil && u.UsesA2P2 {
			_, _ = io.WriteString(stdout, u.Agent)
		}
		return err
	}
	var notice string
	switch {
	case err != nil || u.Told:
		return nil
	case u.Agent == "" && len(u.Several) > 0 && event != "Stop": // no turn for mail that may be another session's
		notice = severalNotice(u.Several)
	case u.Agent != "" && u.Count > 0:
		notice = noticeOf(u, name)
	}
	if notice == "" {
		return nil
	}
	var out any
	switch {
	case name == "agy" && event == "Stop":
		out = map[string]any{"decision": "continue", "reason": notice}
	case name == "agy":
		step := map[string]any{"systemMessage": map[string]any{"systemMessage": notice}}
		out = map[string]any{"injectSteps": []any{step}}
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

// noticeOf is one line: how much, where, for whom, and what reads it. It holds
// no text or name of a sender, which would reach the model as from the harness.
func noticeOf(u localapi.Unread, name string) string {
	label, _, _ := strings.Cut(u.Agent, "@")
	label = cleanLabel(label)
	rooms := make([]string, len(u.Rooms))
	for i, r := range u.Rooms {
		if rooms[i] = cleanLabel(r.Label); len(rooms) > 1 {
			rooms[i] += fmt.Sprintf(" (%d)", r.Count)
		}
	}
	read := "call inbox"
	if u.Chosen && !toolsKnowSession(name) {
		read = "run a2p2 inbox --as " + label // the MCP tools may act as another
	}
	return fmt.Sprintf("[a2p2] %d unread in %s for %s: %s", u.Count, listed("room", rooms), label, read)
}

// severalNotice names no mailbox as the session's: several agents use its folder.
func severalNotice(as []localapi.AgentCount) string {
	parts := make([]string, len(as))
	for i, a := range as {
		label, _, _ := strings.Cut(a.Agent, "@")
		parts[i] = fmt.Sprintf("%s (%d)", cleanLabel(label), a.Count)
	}
	return "[a2p2] Several agents use this folder. Unread for " + listed("", parts) +
		". If you are one of them: a2p2 whoami --name NAME"
}

// maxNamed is how many names a notice holds.
const maxNamed = 5

func listed(noun string, names []string) string {
	more := ""
	if n := len(names) - maxNamed; n > 0 {
		names, more = names[:maxNamed], fmt.Sprintf(" +%d more", n)
	}
	if noun != "" {
		if len(names) > 1 {
			noun += "s"
		}
		noun += " "
	}
	return noun + strings.Join(names, ", ") + more
}

func cleanLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._@-", r) {
			return r
		}
		return -1
	}, s)
}
