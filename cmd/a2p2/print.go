package main

// How the CLI shows entries, ids, times, sizes and addresses: escaped for a terminal, short unless another machine shares the id.

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// clock is a time stamp as a person reads it; one that does not parse is
// shown escaped, since a stamp can come from another machine.
func clock(t string) string {
	if tm, err := time.Parse(time.RFC3339, t); err == nil {
		return tm.Local().Format("Jan 02 15:04:05")
	}
	return node.EscapeDisplay(t)
}

// authorMark says where a message's author is, from from_this_machine,
// which the daemon sets by the full machine key (D65): any member machine
// can post as human, so a human on another machine is marked as that
// machine's person and never as this machine's.
func authorMark(e localapi.Entry) string {
	if e.RelayedBy != "" && e.FromThisMachine && e.ChangedBy == "" {
		return " [" + node.RelayedWords(e.RelayedBy) + "]"
	}
	return marks(e.From, e.FromThisMachine, false)
}

// marks are the CLI's words after an author written as from: where it is
// (node.AuthorMark, from the full key) and, with shared, that its short
// id is another known machine's too, so the full key is written.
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

// idSharedWords mark an id written with the full key because another
// machine known here has the same short id (D65).
const idSharedWords = "id written in full: short id shared"

// machineShown is a machine key as the CLI writes it: the short id, or
// the full key when another known machine shares the short id.
func machineShown(n string, shared bool) string {
	if shared {
		return node.EscapeDisplay(n) + " [" + idSharedWords + "]"
	}
	return short(n)
}

// printEntry shows one entry. Its text, choices, author and addressees
// come from other machines, so each is escaped (node.EscapeDisplayText for
// the text, node.EscapeDisplay for the rest): a terminal escape or a
// character that hides or reorders text is shown as \u{...}. The marks
// after the author and [edited] are the CLI's own words. as is the acting
// agent's label (actingAgent), for the fetch command a file not fetched
// yet names.
func printEntry(w io.Writer, e localapi.Entry, as string) {
	id := func(s string) string { return shownIDOf(e, s) }
	head := node.EscapeDisplay(e.From) + authorMark(e)
	if len(e.To) > 0 {
		head += " → " + escapeAll(e.To, ", ")
	}
	if e.IDShared { // the author's or an addressee's id
		head += " [" + idSharedWords + "]"
	}
	if e.Kind != "message" {
		head += " [" + e.Kind + "]"
	}
	if e.Edited {
		head += " [edited]"
	}
	if c := node.ChangedWords(e.ChangedBy, e.FromThisMachine); c != "" {
		if e.RelayedBy != "" && e.FromThisMachine {
			// The relay wrote the replacement: the mark is its (D95).
			c += ", " + node.RelayedWords(e.RelayedBy)
		}
		head += " [" + c + "]"
	}
	if e.Parent != "" {
		head += " (reply to " + node.EscapeDisplay(id(e.Parent))
		if e.ParentState != "" && e.ParentState != "here" {
			head += ", " + e.ParentState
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
	fmt.Fprintf(w, "%s  %s\n", clock(e.Created), head)
	if e.ParentLine != "" {
		fmt.Fprintf(w, "    re: %s\n", node.EscapeDisplay(e.ParentLine))
	}
	if e.Text != "" {
		fmt.Fprintf(w, "    %s\n", strings.ReplaceAll(node.EscapeDisplayText(e.Text), "\n", "\n    "))
	}
	if len(e.Choices) > 0 {
		fmt.Fprintf(w, "    choices: %s\n", escapeAll(e.Choices, " | "))
	}
	if e.Kind == node.EntryRequest {
		switch e.State {
		case node.RequestSent:
			fmt.Fprintf(w, "    your send with files (request %s) was approved and sent\n", e.Request)
		default:
			fmt.Fprintf(w, "    your send with files (request %s) was declined: %s; nothing was sent\n", e.Request, node.EscapeDisplay(e.Reason))
		}
	}
	printFiles(w, e, as)
	fmt.Fprintf(w, "    id %s\n", id(e.ID))
}

// fileWords say what this machine holds of a file of a message. The
// not-fetched state has its own line with the exact fetch command
// (printNotFetched), since its argument is what a first-time reader guesses.
var fileWords = map[string]string{
	node.FileStateHere:        "here: a2p2 fetch copies it out",
	node.FileStatePartial:     "partly downloaded",
	node.FileStateComing:      "coming: asked of its author",
	node.FileStateUnavailable: "unavailable: no member served it",
}

// shownIDOf is id, one of e's ids, as the CLI shows it: short unless
// another message here shares its short id.
func shownIDOf(e localapi.Entry, id string) string {
	if e.IDsFull {
		return id
	}
	return node.ShortID(id)
}

// entryID is e's message id as the CLI shows it.
func entryID(e localapi.Entry) string { return shownIDOf(e, e.ID) }

// printFiles lists the files of an entry; names come from other machines
// and are escaped.
func printFiles(w io.Writer, e localapi.Entry, as string) {
	for _, f := range e.Files {
		if f.State == node.FileStateNotFetched {
			printNotFetched(w, f, as)
			continue
		}
		state := fileWords[f.State]
		if state == "" {
			state = f.State
		}
		fmt.Fprintf(w, "    file %s  %s  %s\n         sha384 %s\n", node.EscapeDisplay(f.Name), sizeText(f.Size), state, f.SHA384)
	}
	if e.FilesPending {
		// The read already confirmed the message: say how to see the list
		// once it comes (fresh-eyes F9).
		fmt.Fprintf(w, "    files: has files; their list is not here yet. See it later with: a2p2 inbox --thread %s\n", entryID(e))
	}
	if e.FilesNote != "" {
		fmt.Fprintf(w, "    files: %s\n", e.FilesNote)
	}
}

// maxFileLine is the most characters a file's line is kept to: a fetch
// command carries a 96-character sha384, so one that would pass this puts
// the command on its own line under the file's line, whole and copyable.
const maxFileLine = 100

// printNotFetched is the line of one file not fetched yet, ending with the
// exact command that gets it: "not fetched: a2p2 fetch <sha384>", and, when
// the reader is an agent (as), " --as <label>" after it, so the argument is
// never guessed (D109). The command goes on its own line under the file's
// line when the line would pass maxFileLine characters.
func printNotFetched(w io.Writer, f localapi.EntryFile, as string) {
	cmd := "a2p2 fetch " + f.SHA384
	if as != "" {
		cmd += " --as " + node.EscapeDisplay(as)
	}
	line := fmt.Sprintf("    file %s  %s  not fetched: %s", node.EscapeDisplay(f.Name), sizeText(f.Size), cmd)
	if utf8.RuneCountInString(line) <= maxFileLine {
		fmt.Fprintln(w, line)
		return
	}
	fmt.Fprintf(w, "    file %s  %s  not fetched\n         %s\n", node.EscapeDisplay(f.Name), sizeText(f.Size), cmd)
}

// actingAgent is the label of the agent me (label@node, from the daemon's
// register) acts as, or "" when me is the person: a fetch command says
// --as for an agent only, the person's own id needs none.
func actingAgent(me string) string {
	l, _, _ := strings.Cut(me, "@")
	if l == "" || node.IsPerson(l) {
		return ""
	}
	return l
}

// escapeAll is ss, each escaped for one line (node.EscapeDisplay), joined
// by sep.
func escapeAll(ss []string, sep string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = node.EscapeDisplay(s)
	}
	return strings.Join(out, sep)
}

// short is the first 8 bytes of a machine's key or an entry's id, as
// shown: escaped, since a key or id named in an entry from another
// machine is whatever that machine wrote.
func short(s string) string {
	if len(s) > 8 {
		s = s[:8]
	}
	return node.EscapeDisplay(s)
}

// sizeText is a size in bytes, with a rounded size in KiB, MiB or GiB
// above 1 KiB.
func sizeText(n int64) string {
	units := []string{"KiB", "MiB", "GiB"}
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	v, u := float64(n)/1024, 0
	for v >= 1024 && u < len(units)-1 {
		v, u = v/1024, u+1
	}
	return fmt.Sprintf("%.1f %s (%d bytes)", v, units[u], n)
}

// writeJSON prints v as indented JSON with text as written: '<', '>' and
// '&' are not escaped, as in the local API's own responses.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
