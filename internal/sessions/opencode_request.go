package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/prompts"
)

type openCodeRequest struct {
	ID, SessionID, Action, Message string
	Resources                      []string
	Metadata                       struct {
		Files []struct{ File, Patch string }
	}
	Source struct{ Type, MessageID, ID string }
}

var openCodeFields = []string{"id", "sessionID", "action", "resources", "save", "metadata", "source", "message"}

type openCodeTool struct {
	Type, ID, Name string
	State          struct {
		Status string
		Input  json.RawMessage
	}
	Time struct{ Ran float64 }
}

// openCodeAsIs are the tools whose input, written out, is all that they do.
var openCodeAsIs = []string{"read", "glob", "grep", "webfetch", "websearch", "subagent"}

const outsideProject = "external_directory"

// prompt puts together what a request leaves out. Its resources are patterns for
// rules, not what runs: of "a && b" they say "a" and "b", and nothing of another
// folder. So the text is made of the input of the tool that waits.
func (a *openCodeAPI) prompt(ctx context.Context, r openCodeRequest, known bool) (prompts.Prompt, error) {
	at := "/api/session/" + url.PathEscape(r.SessionID)
	var s struct {
		ParentID, Title string
		Location        struct{ Directory string }
	}
	p := prompts.Prompt{ID: r.ID, Session: r.SessionID, Tool: clip(r.Action, maxText), Since: time.Now()}
	if err := a.get(ctx, at, &s); err == errNotRunning {
		return p, err
	}
	p.Folder, p.Name = s.Location.Directory, clip(s.Title, maxText)
	if s.ParentID != "" {
		p.Session = s.ParentID
	}
	var m struct{ Content []json.RawMessage }
	if r.Source.Type == "tool" {
		if err := a.get(ctx, at+"/message/"+url.PathEscape(r.Source.MessageID), &m); err == errNotRunning {
			return p, err
		}
	}
	for _, raw := range m.Content {
		var t openCodeTool // other parts of a message have other shapes
		if json.Unmarshal(raw, &t) != nil || t.Type != "tool" || t.ID != r.Source.ID || t.State.Status != "running" {
			continue
		}
		if ran := fromMillis(t.Time.Ran); !ran.IsZero() {
			p.Since = ran
		}
		p.Text, p.Whole = r.text(t, &p.Folder)
		break
	}
	if p.Text == "" {
		p.Text, p.Whole = r.Action+": "+strings.Join(r.Resources, "\n"), false
	}
	if r.Message != "" {
		p.Text += "\n\n" + r.Message
	}
	p.Whole = p.Whole && known && p.Folder != ""
	fit(&p)
	return p, nil
}

// text writes out what the tool t does if it is allowed, and corrects the folder
// if it runs in another one. A tool that is called by another, as in code that
// calls tools, does not have the input to show.
func (r *openCodeRequest) text(t openCodeTool, folder *string) (text string, whole bool) {
	switch {
	case r.Action == outsideProject:
		text, whole = writtenOut(t.State.Input)
		if t.Name == "shell" {
			text, whole = shellCommand(t.State.Input, folder)
		} else if !slices.Contains(openCodeAsIs, t.Name) && !slices.Contains([]string{"edit", "write", "patch"}, t.Name) {
			whole = false
		}
		if text == "" || len(r.Resources) == 0 {
			return "", false
		}
		return t.Name + " outside the project folder, in " + strings.Join(r.Resources, ", ") + "\n\n" + text, whole
	case r.Action == "shell" && t.Name == "shell":
		return shellCommand(t.State.Input, folder)
	case r.Action == "edit" && t.Name == "patch":
		var in struct{ PatchText string }
		known, err := decode(t.State.Input, &in, "patchText")
		return in.PatchText, known && err == nil && in.PatchText != ""
	case r.Action == "edit" && (t.Name == "edit" || t.Name == "write"):
		whole = len(r.Metadata.Files) > 0
		var all []string
		for _, f := range r.Metadata.Files {
			whole = whole && f.File != "" && strings.Contains(f.Patch, f.File)
			all = append(all, strings.TrimSuffix(f.Patch, "\n"))
		}
		return strings.Join(all, "\n\n"), whole
	case r.Action == t.Name && slices.Contains(openCodeAsIs, t.Name):
		return writtenOut(t.State.Input)
	}
	return "", false
}

func shellCommand(input json.RawMessage, folder *string) (string, bool) {
	var in struct {
		Command, Workdir string
		Background       bool
	}
	known, err := decode(input, &in, "command", "workdir", "description", "timeout", "background")
	if err != nil || in.Command == "" {
		return "", false
	}
	switch {
	case in.Workdir == "":
	case strings.HasPrefix(in.Workdir, "~"):
		*folder, known = in.Workdir, false
	case filepath.IsAbs(in.Workdir):
		*folder = filepath.Clean(in.Workdir)
	default:
		*folder = filepath.Join(*folder, in.Workdir)
	}
	if in.Background {
		return "# in the background\n" + in.Command, known
	}
	return in.Command, known
}

func writtenOut(input json.RawMessage) (string, bool) {
	var b bytes.Buffer
	if json.Indent(&b, input, "", "  ") != nil || b.Len() < 3 { // {}
		return "", false
	}
	return b.String(), true
}
