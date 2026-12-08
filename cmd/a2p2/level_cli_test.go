package main

import (
	"context"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

// TestInboxLevelFlagSetsAndReads: `inbox --level X` sets the acting
// agent's level and then reads at it, as the MCP inbox with level does: it
// prints the levels set and the messages the new level lets in, and marks
// them seen; a room-wide post the level keeps out is not shown. --levels
// only shows the levels, and --level does not combine with --thread.
// Requirements: U2
func TestInboxLevelFlagSetsAndReads(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := context.Background()
	w, err := d.s.Register(ctx, "test", "w", "/w/w")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := d.s.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []node.SendInput{
		{Agent: bob.ID, Room: "team", Text: "hello all"},
		{Agent: bob.ID, Room: "team", Text: "for you", To: []string{w.ID}},
	} {
		if _, err := d.s.Send(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--room", "team", "--level", "addressed")
	if err != nil || !strings.Contains(out, "level addressed in team") || !strings.Contains(out, "for you") || strings.Contains(out, "hello all") {
		t.Fatalf("inbox --level: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--room", "team"); err != nil || !strings.Contains(out, "no unread messages") {
		t.Fatalf("after the read: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--levels"); err != nil || !strings.Contains(out, "team\taddressed") {
		t.Fatalf("--levels: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "w", "--level", "all", "--thread", "abc"); err == nil || !strings.Contains(err.Error(), "leave out --thread") {
		t.Fatalf("--level with --thread: %v", err)
	}
}

// TestSendWithChoicesAsksAQuestion: `send --choice` offers answers, as the
// ask_human tool's choices do, and the message carries them in order; more
// than eight are refused by the daemon.
// Requirements: A1
func TestSendWithChoicesAsksAQuestion(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := context.Background()
	if _, err := d.s.Register(ctx, "test", "w", "/w/w"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "w", "--to", "human", "--choice", "ship it", "--choice", "wait", "deploy now?")
	if err != nil || len(strings.TrimSpace(out)) != 12 {
		t.Fatalf("send --choice: %q %v", out, err)
	}
	es, err := d.s.History(ctx, "", "local", "", 10)
	if err != nil || len(es) != 1 || strings.Join(es[0].Choices, "|") != "ship it|wait" {
		t.Fatalf("history: %+v %v", es, err)
	}
	args := []string{"--as", "w"}
	for i := 0; i < 9; i++ {
		args = append(args, "--choice", "c"+string(rune('0'+i)))
	}
	if _, _, err := d.run(t, false, "", "send", append(args, "too many")...); err == nil {
		t.Fatal("nine choices were taken")
	}
}

// TestABareToNamesTheAgentsItMayMean: `send --to bob` where an agent
// labelled bob is known here is refused with "did you mean bob@...?",
// never sent to it (a label carries no authority); a bare label known
// nowhere is refused by the daemon as before.
// Requirements: A1
func TestABareToNamesTheAgentsItMayMean(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := context.Background()
	bob, err := d.s.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Register(ctx, "test", "w", "/w/w"); err != nil {
		t.Fatal(err)
	}
	_, _, err = d.run(t, false, "", "send", "--as", "w", "--to", "bob", "hi")
	if err == nil || !strings.Contains(err.Error(), "did you mean "+bob.ID+"?") {
		t.Fatalf("bare --to bob: %v", err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "w", "--to", "nobody", "hi"); err == nil || strings.Contains(err.Error(), "did you mean") {
		t.Fatalf("bare --to nobody: %v", err)
	}
	if out, _, err := d.run(t, false, "", "send", "--as", "w", "--to", bob.ID, "hi"); err != nil || out == "" {
		t.Fatalf("--to %s: %q %v", bob.ID, out, err)
	}
}
