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

const WakePrompt = "[a2p2] Check inbox. Confirm reviewed pages. Resume quietly."

type hookInput struct {
	Cwd        any `json:"cwd,case:strict"`
	Prompt     any `json:"prompt,case:strict"`
	Workspaces any `json:"workspacePaths,case:strict"`
	StopActive any `json:"stop_hook_active,case:strict"`
	Continuing any `json:"continuationActive,case:strict"`
	Mode       any `json:"permission_mode,case:strict"`
	Invocation any `json:"invocationNum,case:strict"`
	LastInput  any `json:"lastUserInput,case:strict"`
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
		if prompt, _ := said.(string); strings.TrimSpace(prompt) == WakePrompt {
			return nil
		}
	}
	mode, _ := in.Mode.(string)
	wakes := name == "claude" && Wakes(wake, mode)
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
	if err != nil || u.Count == 0 || u.Agent == "" {
		return nil
	}
	u.NoListener = u.NoListener && name != "codex" && !(wakes && WakeInstalled(Options{}))
	notice := notice(u)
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

func notice(u localapi.Unread) string {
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
