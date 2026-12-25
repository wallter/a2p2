package sessions

import (
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/prompts"
)

const codexFiles = "file change"

type codexFile struct {
	Path, Diff string
	Kind       struct {
		Type     string
		MovePath string `json:"move_path"`
	}
}

// describe writes changes of files out. They are whole if each says what it does.
func describe(files []codexFile) codexChanges {
	c := codexChanges{whole: len(files) > 0}
	var b strings.Builder
	for _, f := range files {
		what := map[string]string{"add": "New file ", "delete": "Delete ", "update": "Change "}[f.Kind.Type]
		if what == "" {
			what, c.whole = "Unknown change of ", false
		}
		if f.Path == "" || f.Kind.Type == "update" && f.Diff == "" && f.Kind.MovePath == "" {
			c.whole = false
		}
		b.WriteString(what + f.Path)
		if f.Kind.MovePath != "" {
			b.WriteString("\nand move it to " + f.Kind.MovePath)
		}
		b.WriteString("\n" + strings.TrimSuffix(f.Diff[:min(len(f.Diff), prompts.MaxText+1)], "\n") + "\n\n")
		if b.Len() > prompts.MaxText {
			c.whole = false
			break
		}
	}
	c.text = strings.TrimSuffix(b.String(), "\n\n")
	return c
}

// codexPrompt makes a prompt of a request, with the thread as its session. ok is
// false for a kind a2p2 does not know. What can be allowed is a command or a
// change of files on this computer and nothing that comes with it: no access to a
// network, no input for a running program, no right that lasts.
func codexPrompt(m codexMessage, files func(thread, item string) (codexChanges, bool)) (p prompts.Prompt, item string, ok bool) {
	var r struct {
		ThreadID, ItemID, Kind, Command, Cwd, Reason, EnvironmentID string

		StartedAtMs            float64
		NetworkApprovalContext *struct{ Host, Protocol string }
		AvailableDecisions     []any
	}
	// Not named, so never allowed: networkApprovalContext, grantRoot, approvalId, additionalPermissions.
	known, err := decode(m.Params, &r, "threadId", "turnId", "itemId", "kind", "command", "cwd", "reason", "environmentId", "startedAtMs",
		"commandActions", "availableDecisions", "proposedExecpolicyAmendment", "proposedNetworkPolicyAmendments")
	if err != nil || r.ThreadID == "" || r.ItemID == "" {
		return p, "", false
	}
	p = prompts.Prompt{Session: r.ThreadID, Folder: r.Cwd, Since: fromMillis(r.StartedAtMs), Whole: known}
	switch m.Method {
	case "item/commandExecution/requestApproval":
		p.Tool, p.Text = "command", r.Command
		p.Whole = p.Whole && r.Command != "" && r.Cwd != "" && (r.Kind == "" || r.Kind == "command") && (r.EnvironmentID == "" || r.EnvironmentID == "local")
		if n := r.NetworkApprovalContext; n != nil {
			p.Tool, p.Text = "network", n.Protocol+" access to "+n.Host+"\n"+r.Command
		} else if r.Kind != "" && r.Kind != "command" {
			p.Tool = clip(r.Kind, maxText)
		}
	case "item/fileChange/requestApproval":
		p.Tool = codexFiles
		c, found := files(r.ThreadID, r.ItemID)
		p.Text, p.Whole = c.text, p.Whole && found && c.whole
	default:
		return p, "", false
	}
	if p.Text == "" {
		p.Text, p.Whole = "Codex did not say what it asks for.", false
	}
	if r.Reason != "" {
		p.Text += "\n\nReason given: " + r.Reason
	}
	accept := r.AvailableDecisions == nil || slices.Contains(r.AvailableDecisions, any("accept"))
	p.Whole = p.Whole && accept
	fit(&p)
	return p, r.ItemID, true
}
