package main

// The terms of a request a person decides, as confirm, room, join and alerts show them.

import (
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// approvalText is a sentence the daemon wrote with node.Isolate (the text
// of a request, the join preview) as a terminal shows it. A terminal that
// orders text by direction could move right-to-left text in a remote
// string across the words around it, so when an isolated part holds any,
// each such part is shown as [1], [2] in the sentence and on its own line
// after it, under indent, where it cannot reorder anything else. Other
// parts stay in place.
func approvalText(text, indent string) string {
	var b, after strings.Builder
	n := 0
	for _, p := range node.Isolated(text) {
		if !p.Isolated || !node.RightToLeft(p.Text) {
			b.WriteString(p.Text)
			continue
		}
		n++
		fmt.Fprintf(&b, "[%d]", n)
		fmt.Fprintf(&after, "\n%s[%d] %s", indent, n, p.Text)
	}
	return b.String() + after.String()
}

// The daemon describes the action, room ID, full fingerprint, role, history
// and second signature in Text. Keep those terms together for review.
func printTerms(w io.Writer, q localapi.Request) {
	fmt.Fprintf(w, "Request %s\n  If approved: %s\n", q.ID, approvalText(q.Text, "    "))
	if q.Warning != "" { // escaped and isolated by the daemon, as Text is
		fmt.Fprintf(w, "  WARNING: %s\n", approvalText(q.Warning, "    "))
	}
	if q.Kind == store.RequestSendFiles {
		printSendTerms(w, q)
		return
	}
	if q.Name != "" && q.Kind != store.RequestNetwork {
		fmt.Fprintln(w, "  "+nameNote(q))
	}
	if q.Deadline != "" {
		fmt.Fprintf(w, "  Invite expires %s\n", clock(q.Deadline))
	}
}

// nameNote says who chose the name a request carries (node.NameFrom*),
// so that a name another admin wrote is not read as the machine's own.
func nameNote(q localapi.Request) string {
	switch q.NameFrom {
	case node.NameFromMachine:
		return "The machine chose its own name. Check its fingerprint."
	case node.NameFromAdmin:
		return "The admin who signed the first entry chose this name. Check the fingerprint against the room's members."
	case node.NameFromHere:
		return "The name was given on this machine. Check the fingerprint."
	}
	return "Check the machine's fingerprint, not its name."
}

// printSendTerms shows every term of a send with files (DESIGN 12 item
// 8): the daemon has escaped controls and bidirectional characters in
// paths, names and lines, so each path is shown in full as resolved from
// the file opened.
func printSendTerms(w io.Writer, q localapi.Request) {
	// The daemon escaped the text, paths, names and the replaced line;
	// agent ids are escaped here: the author of a parent is another
	// machine's.
	fmt.Fprintf(w, "  agent     %s\n", node.EscapeDisplay(q.Agent))
	fmt.Fprintf(w, "  room      %s (%s)\n", node.EscapeDisplay(q.RoomLabel), q.Room)
	switch {
	case len(q.To) == 1 && q.To[0] == node.Everyone:
		fmt.Fprintf(w, "  to        everyone in the room (%d members)\n", q.Members)
	case len(q.To) > 0:
		fmt.Fprintf(w, "  to        %s\n", escapeAll(q.To, ", "))
	case q.ReplyTo != "" && q.ReplyAuthor != "":
		fmt.Fprintf(w, "  to        %s, the author of message %s\n", node.EscapeDisplay(q.ReplyAuthor), node.EscapeDisplay(q.ReplyTo))
	case q.ReplyTo != "":
		fmt.Fprintf(w, "  to        the author of message %s\n", node.EscapeDisplay(q.ReplyTo))
	}
	if q.ReplyTo != "" {
		fmt.Fprintf(w, "  reply to  %s\n", node.EscapeDisplay(q.ReplyTo))
	}
	if q.Replaces != nil {
		fmt.Fprintf(w, "  replaces  %s: \"%s\"\n", node.EscapeDisplay(q.Replaces.ID), q.Replaces.Line)
		if q.Replaces.Version != "" {
			fmt.Fprintf(w, "            its version %s\n", node.EscapeDisplay(q.Replaces.Version))
		}
		fmt.Fprintln(w, "            the replacement keeps its recipients and has only the files listed here")
	}
	// the whole text, each line escaped by the daemon
	body := q.Body
	if body == "" {
		body = q.TextLine
	}
	for i, line := range strings.Split(body, "\n") {
		label := "text"
		if i > 0 {
			label = ""
		}
		fmt.Fprintf(w, "  %-9s | %s\n", label, line)
	}
	for i, f := range q.Files {
		fmt.Fprintf(w, "  file %d    %s\n", i+1, f.Path)
		kept := ""
		if f.Kept {
			kept = ", kept from the message replaced"
		}
		fmt.Fprintf(w, "            %s, %s, sha384 %s%s\n", f.Name, sizeText(f.Size), f.SHA384, kept)
	}
	fmt.Fprintf(w, "  terms     %s\n", q.Terms)
	if q.Deadline != "" {
		fmt.Fprintf(w, "  Expires %s, declined unless approved\n", clock(q.Deadline))
	}
}
