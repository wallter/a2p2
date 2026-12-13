package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// The CLI's text shows 12-character message ids, and a reply carries a
// line with the first words of the message it answers (escaped: they come
// from another machine). An entry whose short id another message here
// shares is shown with its ids in full.
func TestCLIInboxShowsShortIDsAndTheStartOfTheMessageAReplyAnswers(t *testing.T) {
	id, parent := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	e := localapi.Entry{Kind: "message", ID: id, From: "lead@1a2b3c4d", Parent: parent, ParentState: "here",
		ParentLine: "QUESTION: which clock\u202e?", Created: "2026-12-07T10:00:00Z", Text: "Scheduler clock."}
	var b bytes.Buffer
	printEntry(&b, e, "")
	out := b.String()
	for _, want := range []string{"(reply to " + parent[:12] + ")", "\n    re: QUESTION: which clock\\u{202e}?\n", "\n    id " + id[:12] + "\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, id[:13]) || strings.Contains(out, parent[:13]) {
		t.Fatalf("a full id in:\n%s", out)
	}
	e.IDsFull = true
	b.Reset()
	printEntry(&b, e, "")
	if !strings.Contains(b.String(), "    id "+id+"\n") || !strings.Contains(b.String(), "(reply to "+parent+")") {
		t.Fatalf("ids shared at 12 characters, not in full:\n%s", b.String())
	}
}
