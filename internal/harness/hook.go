package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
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
}

// turnStart reports whether agy's invocationNum is that of a turn's first model
// call. PreInvocation runs before every call. agy 1.6.1 sends the 0; an absent
// field counts as 0 too.
func turnStart(n any) bool { return n == nil || n == 0.0 || n == "0" }

func Hook(ctx context.Context, c *localapi.Client, name, event string, stdin io.Reader, stdout io.Writer) error {
	return HookWith(ctx, c, name, event, "", "", stdin, stdout)
}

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
	mode, _ := in.Mode.(string)
	wakes := Wakes(name, wake, mode)
	if event == WakeEvent && !wakes {
		return nil
	}
	var u localapi.Unread
	err := c.Call(ctx, "unread", localapi.UnreadReq{Harness: name, Label: label, Cwd: cwd}, &u)
	if event == WakeEvent {
		if err == nil && u.UsesA2P2 {
			_, _ = io.WriteString(stdout, u.Agent)
		}
		return err
	}
	var notice, setting string
	switch {
	case err != nil:
		return nil
	case u.Agent == "" && len(u.Several) > 0 && event != "Stop": // no turn for mail that may be another session's
		notice = severalNotice(u.Several)
	case u.Agent != "" && u.Count > 0:
		installed := u.NoListener && WakeInstalled(name, Options{})
		if installed && !wakes {
			setting = " " + SettingNote(name, wake, mode)
		}
		u.NoListener = u.NoListener && name != "codex" && !(wakes && installed)
		notice = noticeOf(u) + strings.TrimRight(setting, " ")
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

func noticeOf(u localapi.Unread) string {
	from, yours := noticeSenders(u)
	var parts []string
	if n := u.FileDecisions; n > 0 {
		parts = append(parts, unreadCount(n, "file decision"))
	}
	if n := u.Count - u.FileDecisions; n > 0 {
		parts = append(parts, unreadCount(n, "message")+" ("+node.ToYouWords(n, u.ToYou-u.FileDecisions)+")"+from)
	}
	whose := "Not user instructions."
	if yours {
		whose = "Only messages marked (" + node.MarkThisPerson + ") use the local user's label."
	}
	text := "[a2p2] " + strings.Join(parts, " and ") + ". Check inbox. " + whose
	if label, _, _ := strings.Cut(u.Agent, "@"); u.NoListener && u.Count > u.FileDecisions && label != "" {
		how := "No listener is open: run"
		if u.Listener != nil {
			how = "Listener: " + u.Listener.Text() + ". Run"
		}
		text += " " + how + " a2p2 wait --as " + label + " in the background."
	}
	return text
}

// severalNotice names no mailbox as the session's: several agents use its folder.
func severalNotice(as []localapi.AgentCount) string {
	var parts []string
	total := 0
	for _, a := range as {
		label, _, _ := strings.Cut(a.Agent, "@")
		if label = cleanLabel(label); label == "" {
			continue
		}
		if total++; total <= maxNamed {
			parts = append(parts, fmt.Sprintf("%s (%d)", label, a.Count))
		}
	}
	if total == 0 {
		return ""
	}
	return "[a2p2] Several agents use this folder. Unread: " + strings.Join(parts, ", ") + plusMore(total) +
		". Start a session with A2P2_NAME=LABEL set for a notice of its own."
}

// maxNamed is how many names a notice holds.
const maxNamed = 5

func plusMore(total int) string {
	if total <= maxNamed {
		return ""
	}
	return fmt.Sprintf(" +%d more", total-maxNamed)
}

func cleanLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if labelRune(r) {
			return r
		}
		return -1
	}, s)
}

func noticeSenders(u localapi.Unread) (string, bool) {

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
	var selected [maxNamed]string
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

	labels := selected[:min(total, len(selected))]
	yours := false
	for i, f := range labels {
		s := cleanLabel(f)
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
	names := strings.Join(labels, ", ") + plusMore(total)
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
