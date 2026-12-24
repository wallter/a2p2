package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func extractThreadContinueArgs(t *testing.T, out string) []string {
	t.Helper()
	const prefix = "(more in thread: run a2p2 "
	idx := strings.Index(out, prefix)
	if idx < 0 {
		t.Fatalf("missing continuation hint in:\n%s", out)
	}
	rest := out[idx+len(prefix):]
	end := strings.Index(rest, ")")
	if end < 0 {
		t.Fatalf("unterminated continuation hint in:\n%s", out)
	}
	return strings.Fields(rest[:end])
}

func TestInboxThreadMaxBytesPagesAndPrintsExecutableContinuationHint(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ctx := t.Context()
	alice, err := d.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	registerBob(t, d)

	root, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Text: "root " + strings.Repeat("a", 600), To: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, ReplyTo: root.ID, To: []string{"bob"}, Text: "reply1 " + strings.Repeat("b", 600)})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, ReplyTo: r1.ID, To: []string{"bob"}, Text: "reply2 " + strings.Repeat("c", 600)})
	if err != nil {
		t.Fatal(err)
	}

	out1, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--max-bytes", "1300")
	if err != nil {
		t.Fatalf("thread page 1 text: %v", err)
	}
	wantHint := "(more in thread: run a2p2 inbox --as bob --thread " + root.ID[:12] + " --after " + root.ID[:12] + " --max-bytes 1300)"
	if !strings.Contains(out1, wantHint) {
		t.Fatalf("page 1 missing hint %q:\n%s", wantHint, out1)
	}

	nextArgs := extractThreadContinueArgs(t, out1)
	out2, _, err := d.run(t, false, "", nextArgs[0], nextArgs[1:]...)
	if err != nil || !strings.Contains(out2, "reply1 ") {
		t.Fatalf("page 2 via printed hint %v: %q %v", nextArgs, out2, err)
	}
	if _, _, err := d.run(t, false, "", "ack", "--as", "bob", r1.ID[:12]); err != nil {
		t.Fatalf("bob should have a shown receipt for reply1 after running continuation command: %v", err)
	}

	nextArgs2 := extractThreadContinueArgs(t, out2)
	out3, _, err := d.run(t, false, "", nextArgs2[0], nextArgs2[1:]...)
	if err != nil || !strings.Contains(out3, "reply2 ") || strings.Contains(out3, "(more in thread:") {
		t.Fatalf("page 3 via printed hint %v: %q %v", nextArgs2, out3, err)
	}

	j1, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--max-bytes", "1300", "--json")
	if err != nil {
		t.Fatalf("thread page 1 json: %v", err)
	}
	var p1 localapi.Entries
	if err := json.Unmarshal([]byte(j1), &p1); err != nil || len(p1.Entries) != 1 || p1.Entries[0].ID != root.ID || !p1.More {
		t.Fatalf("page 1 = %+v %v", p1, err)
	}
	j3, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--after", r1.ID[:12], "--max-bytes", "1300", "--json")
	if err != nil {
		t.Fatalf("thread page 3 json: %v", err)
	}
	var p3 localapi.Entries
	if err := json.Unmarshal([]byte(j3), &p3); err != nil || len(p3.Entries) != 1 || p3.Entries[0].ID != r2.ID || p3.More {
		t.Fatalf("page 3 json = %+v %v", p3, err)
	}

	personOut, _, err := d.run(t, true, "", "inbox", "--thread", root.ID[:12], "--max-bytes", "1300")
	if err != nil || !strings.Contains(personOut, "run a2p2 inbox --person --thread "+root.ID[:12]) {
		t.Fatalf("person continuation hint: %q %v", personOut, err)
	}
}
