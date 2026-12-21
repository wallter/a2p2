package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func approvalText(text, indent string) string {
	var b, after strings.Builder
	n := 0
	for _, p := range display.Isolated(text) {
		if !p.Isolated || !display.RightToLeft(p.Text) {
			b.WriteString(p.Text)
			continue
		}
		n++
		fmt.Fprintf(&b, "[%d]", n)
		fmt.Fprintf(&after, "\n%s[%d] %s", indent, n, p.Text)
	}
	return b.String() + after.String()
}

func printTerms(w io.Writer, q localapi.Request) {
	fmt.Fprintf(w, "Request %s\n  If approved: %s\n", q.ID, approvalText(q.Text, "    "))
	if q.Warning != "" {
		fmt.Fprintf(w, "  WARNING: %s\n", approvalText(q.Warning, "    "))
	}
	if q.Kind == store.RequestSendFiles {
		printSendTerms(w, q)
		return
	}
	if q.Name != "" && q.Kind != store.RequestNetwork {
		fmt.Fprintln(w, "  "+nameNote(q))
	}
	if q.Created != "" {
		fmt.Fprintf(w, "  Requested %s\n", createdText(q.Created))
	}
	if q.Deadline != "" {
		fmt.Fprintf(w, "  Invite expires %s\n", clock(q.Deadline))
	}
}

func createdText(t string) string {
	age := compactAge(t)
	switch {
	case age == "":
		return clock(t)
	case strings.HasSuffix(age, "(clock ahead)"):
		return age
	default:
		return clock(t) + " (" + age + " ago)"
	}
}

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

func printSendTerms(w io.Writer, q localapi.Request) {

	fmt.Fprintf(w, "  agent     %s\n", display.EscapeDisplay(q.Agent))
	fmt.Fprintf(w, "  room      %s (%s)\n", display.EscapeDisplay(q.RoomLabel), q.Room)
	switch {
	case len(q.To) == 1 && q.To[0] == node.Everyone:
		fmt.Fprintf(w, "  to        everyone in the room (%d members)\n", q.Members)
	case len(q.To) > 0:
		fmt.Fprintf(w, "  to        %s\n", escapeAll(q.To, ", "))
	case q.ReplyTo != "" && q.ReplyAuthor != "":
		fmt.Fprintf(w, "  to        %s, the author of message %s\n", display.EscapeDisplay(q.ReplyAuthor), display.EscapeDisplay(q.ReplyTo))
	case q.ReplyTo != "":
		fmt.Fprintf(w, "  to        the author of message %s\n", display.EscapeDisplay(q.ReplyTo))
	}
	if q.ReplyTo != "" {
		fmt.Fprintf(w, "  reply to  %s\n", display.EscapeDisplay(q.ReplyTo))
	}
	if q.Replaces != nil {
		fmt.Fprintf(w, "  replaces  %s: \"%s\"\n", display.EscapeDisplay(q.Replaces.ID), q.Replaces.Line)
		if q.Replaces.Version != "" {
			fmt.Fprintf(w, "            its version %s\n", display.EscapeDisplay(q.Replaces.Version))
		}
		fmt.Fprintln(w, "            the replacement keeps its recipients and has only the files listed here")
	}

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
	if q.Created != "" {
		fmt.Fprintf(w, "  Staged %s\n", createdText(q.Created))
	}
	if q.Deadline != "" {
		fmt.Fprintf(w, "  Expires %s, declined unless approved\n", clock(q.Deadline))
	}
}
