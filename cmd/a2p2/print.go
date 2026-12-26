package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func clock(t string) string {
	if tm, err := time.Parse(time.RFC3339, t); err == nil {
		return tm.Local().Format("Jan 02 15:04:05")
	}
	return display.EscapeDisplay(t)
}

func authorMark(e localapi.Entry) string {
	if m := node.TextMark(e.From, e.ChangedBy, e.FromThisMachine); m != "" {
		return " [" + m + "]"
	}
	return ""
}

func marks(from string, here, shared bool) string {
	out := ""
	if m := node.AuthorMark(from, here); m != "" {
		out += " [" + m + "]"
	}
	if shared {
		out += " [" + idSharedWords + "]"
	}
	return out
}

const idSharedWords = "id written in full: short id shared"

func machineShown(n string, shared bool) string {
	if shared {
		return display.EscapeDisplay(n) + " [" + idSharedWords + "]"
	}
	return short(n)
}

func printEntry(w io.Writer, e localapi.Entry, as string, showRoom bool) {
	id := func(s string) string { return shownIDOf(e, s) }
	head := display.EscapeDisplay(e.From) + authorMark(e)
	if len(e.To) > 0 {
		head += " → " + escapeAll(e.To, ", ")
	}
	if e.OnlyYou {
		head += " [only you]"
	}
	if e.IDShared {
		head += " [" + idSharedWords + "]"
	}
	if e.Kind != "message" {
		head += " [" + display.EscapeDisplay(e.Kind) + "]"
	}
	if e.Edited {
		head += " [edited]"
	}
	if c := node.ChangedWords(e.ChangedBy, e.FromThisMachine); c != "" {
		head += " [" + c + "]"
	}
	if e.Parent != "" {
		head += " (reply to " + id(e.Parent)
		if e.ParentState != "" && e.ParentState != "here" {
			head += ", " + display.EscapeDisplay(e.ParentState)
		}
		head += ")"
	}
	if e.AuthorRemoved {
		head += " [author no longer a member]"
	}
	if e.Late {
		head += " [late]"
	}
	if e.AskHandled {
		head += " [asks for handled reports]"
	}
	if e.Skipped {
		head += " [skipped by your level]"
	}
	if showRoom && e.RoomLabel != "" {
		head += " [room:" + display.EscapeDisplay(e.RoomLabel) + "]"
	}
	fmt.Fprintf(w, "%s  %s\n", clock(e.Created), head)
	if e.ParentLine != "" {
		fmt.Fprintf(w, "    re: %s\n", display.EscapeDisplay(e.ParentLine))
	}
	if e.Text != "" {
		fmt.Fprintf(w, "    %s\n", strings.ReplaceAll(display.EscapeDisplayText(e.Text), "\n", "\n    "))
	}
	if e.TextCut > 0 {
		fmt.Fprintf(w, "    (cut, %d bytes left out. It stays unread until you read it whole: a2p2 inbox --thread %s)\n", e.TextCut, id(e.ID))
	}
	if len(e.Choices) > 0 {
		cs := make([]string, len(e.Choices))
		for i, c := range e.Choices {
			cs[i] = display.EscapeChoice(c)
		}
		fmt.Fprintf(w, "    choices: %s\n", strings.Join(cs, " | "))
	}
	if e.Kind == node.EntryRequest {
		switch e.State {
		case node.RequestSent:
			fmt.Fprintf(w, "    your send with files (request %s) was approved and sent\n", display.EscapeDisplay(e.Request))
		default:
			fmt.Fprintf(w, "    your send with files (request %s) was declined: %s; nothing was sent\n", display.EscapeDisplay(e.Request), display.EscapeDisplay(e.Reason))
		}
	}
	printFiles(w, e, as)
	fmt.Fprintf(w, "    id %s\n", id(e.ID))
}

var fileWords = map[string]string{
	node.FileStateHere:        "here: a2p2 fetch copies it out",
	node.FileStatePartial:     "partly downloaded",
	node.FileStateComing:      "coming: asked of its author",
	node.FileStateUnavailable: "unavailable: no member served it",
}

// shownIDOf is an id for the terminal. Another computer may call anything one.
func shownIDOf(e localapi.Entry, id string) string {
	if !e.IDsFull {
		id = node.ShortID(id)
	}
	return display.EscapeDisplay(id)
}

func entryID(e localapi.Entry) string { return shownIDOf(e, e.ID) }

func printFiles(w io.Writer, e localapi.Entry, as string) {
	for _, f := range e.Files {
		if f.State == node.FileStateNotFetched {
			printNotFetched(w, f, as)
			continue
		}
		state := fileWords[f.State]
		if state == "" {
			state = display.EscapeDisplay(f.State)
		}
		fmt.Fprintf(w, "    file %s  %s  %s\n         sha384 %s\n", display.EscapeDisplay(f.Name), sizeText(f.Size), state, display.EscapeDisplay(f.SHA384))
	}
	if e.FilesPending {
		fmt.Fprintln(w, "    files: has files; their list is not here yet. It stays unread until it is: run a2p2 inbox again.")
	}
	if e.FilesNote != "" {
		fmt.Fprintf(w, "    files: %s\n", display.EscapeDisplay(e.FilesNote))
	}
}

// fetchPrefix is as much of a file's hash as the fetch command needs.
const fetchPrefix = 12

func printNotFetched(w io.Writer, f localapi.EntryFile, as string) {
	cmd := "a2p2 fetch " + display.EscapeDisplay(f.SHA384[:min(fetchPrefix, len(f.SHA384))])
	if as != "" {
		cmd += " --as " + display.EscapeDisplay(as)
	}
	fmt.Fprintf(w, "    file %s  %s  not fetched: %s\n         sha384 %s\n", display.EscapeDisplay(f.Name), sizeText(f.Size), cmd, display.EscapeDisplay(f.SHA384))
}

func actingAgent(me string) string {
	l, _, _ := strings.Cut(me, "@")
	if l == "" || node.IsPerson(l) {
		return ""
	}
	return l
}

func escapeAll(ss []string, sep string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = display.EscapeDisplay(s)
	}
	return strings.Join(out, sep)
}

func short(s string) string {
	return display.EscapeDisplay(core.ShortNode(s))
}

func sizeText(n int64) string {
	return display.FormatBytesDetailed(n)
}

func compactAge(t string) string {
	tm, err := time.Parse(time.RFC3339, t)
	if err != nil {
		return ""
	}
	d := time.Since(tm)
	switch {
	case d < 0:
		return clock(t) + " (clock ahead)"
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func newJSONEncoder(w io.Writer) *json.Encoder { return core.NewJSONEncoder(w) }

func writeJSON(w io.Writer, v any) error {
	return newJSONEncoder(w).Encode(v)
}
