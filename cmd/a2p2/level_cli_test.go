package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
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
		{Agent: bob.ID, Room: "team", Text: "hello all", To: []string{"everyone"}},
		{Agent: bob.ID, Room: "team", Text: "@everyone check in"},
		{Agent: bob.ID, Room: "team", Text: "for you", To: []string{w.ID}},
	} {
		if _, err := d.s.Send(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--room", "team", "--level", "addressed")
	if err != nil || !strings.Contains(out, "level addressed in team") || !strings.Contains(out, "for you") ||
		!strings.Contains(out, "@everyone check in") || strings.Contains(out, "hello all") {
		t.Fatalf("inbox --level: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--room", "team"); err != nil || !strings.Contains(out, "no unread messages") {
		t.Fatalf("after the read: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--levels"); err != nil || !strings.Contains(out, "team\taddressed") {
		t.Fatalf("--levels: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "w", "--levels", "--room", "team", "--peek", "--wait", "0", "--limit", "0"); err != nil || strings.TrimSpace(out) != "team\taddressed" {
		t.Fatalf("room levels: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "w", "--level", "all", "--thread", "abc"); err == nil || !strings.Contains(err.Error(), "leave out --thread") {
		t.Fatalf("--level with --thread: %v", err)
	}
}

// Requirements: D10
func TestRoomWideReplyCanRequestHandlingReports(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	parent := d.mailBob(t, "alice", "ready?")
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bob", "--reply-to", parent, "--to", "everyone", "--ask-handled", "please review"); err != nil {
		t.Fatal(err)
	}
	es, err := d.s.History(t.Context(), "", "local", "", 10)
	if err != nil || len(es) != 2 {
		t.Fatalf("history: %+v %v", es, err)
	}
	for _, e := range es {
		if e.ID != parent && (e.Parent != parent || len(e.To) != 0 || !e.AskHandled) {
			t.Fatalf("room-wide reply: %+v", e)
		}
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
	if err != nil || len(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])) != 12 {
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

// [D109] After a send --choice succeeds, the CLI says where the person
// answers the question, in the reply's own form, naming the message by
// the id printed, on stderr: stdout is the id alone, with choices or
// without.
func TestSendWithChoicesSaysWhereThePersonAnswers(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := context.Background()
	if _, err := d.s.Register(ctx, "test", "w", "/w/w"); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := d.run(t, false, "", "send", "--as", "w", "--to", "human", "--choice", "ship it", "deploy now?")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	if len(id) != 12 {
		t.Fatalf("send --choice: stdout %q", out)
	}
	want := "the person answers in a2p2 ui, or in their own terminal (not an agent's shell): a2p2 send --reply-to " + id + " <choice>"
	if !strings.Contains(errOut, want) {
		t.Fatalf("stderr %q lacks %q", errOut, want)
	}
	out, errOut, err = d.run(t, false, "", "send", "--as", "w", "--to", "human", "plain")
	if err != nil || len(strings.TrimSpace(out)) != 12 || strings.Contains(out+errOut, "the person answers") {
		t.Fatalf("send without choices: %q %q %v", out, errOut, err)
	}
	// A question to an agent alone never reaches the person: no hint.
	if _, err := d.s.Register(ctx, "test", "v", "/w/v"); err != nil {
		t.Fatal(err)
	}
	out, errOut, err = d.run(t, false, "", "send", "--as", "w", "--to", "v", "--choice", "yes", "ok?")
	if err != nil || strings.Contains(out+errOut, "the person answers") {
		t.Fatalf("a question to an agent: %q %q %v", out, errOut, err)
	}
}

// `send --to bob` reaches the one bob known here and says who that is
// (D108); a name known nowhere is refused.
// Requirements: A1
func TestSendToANameWithoutItsMachine(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Register(t.Context(), "test", "w", "/w/w"); err != nil {
		t.Fatal(err)
	}
	if _, serr, err := d.run(t, false, "", "send", "--as", "w", "--to", "bob", "hi"); err != nil || !strings.Contains(serr, "to "+bob.ID) {
		t.Fatalf("--to bob: %q %v", serr, err)
	}
	p := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, serr, err := d.run(t, false, "", "send", "--as", "w", "--to", "bob", "--file", p, "a file"); err != nil || !strings.Contains(serr, "to "+bob.ID) {
		t.Fatalf("--to bob --file: %q %v", serr, err)
	}
	if v, err := d.s.Inbox(t.Context(), bob.ID, "", node.InboxOpts{}); err != nil || len(v.Entries) != 2 {
		t.Fatalf("bob has %d messages, %v", len(v.Entries), err)
	}
	// In the local room a bare label is this machine's agent, held until it
	// registers (D108), with text and with a file.
	if _, serr, err := d.run(t, false, "", "send", "--as", "w", "--to", "nobody", "hi"); err != nil || !strings.Contains(serr, "until it first uses a2p2") {
		t.Fatalf("--to nobody: %q %v", serr, err)
	}
	if _, serr, err := d.run(t, false, "", "send", "--as", "w", "--to", "nobody", "--file", p, "a file"); err != nil || !strings.Contains(serr, "to nobody@") {
		t.Fatalf("--to nobody --file: %q %v", serr, err)
	}
	if _, serr, err := d.run(t, false, "", "send", "--as", "w", "--to", bob.ID, "hi"); err != nil || strings.Contains(serr, "to bob") {
		t.Fatalf("--to %s: %q %v", bob.ID, serr, err)
	}
}

// A replace says on stderr what it did, so a withdraw is not a bare id:
// "replaced the text of ID" or "withdrew ID"; stdout stays the id alone
// (trials, round 4).
func TestSendReplacesSaysWhetherItReplacedOrWithdrew(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(context.Background(), "test", "w", "/w/w"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "w", "first")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	out, errOut, err := d.run(t, false, "", "send", "--as", "w", "--replaces", id, "second")
	if err != nil || strings.TrimSpace(out) != id || !strings.Contains(errOut, "replaced the text of "+id) {
		t.Fatalf("replace: %q %q %v", out, errOut, err)
	}
	out, errOut, err = d.run(t, false, "", "send", "--as", "w", "--replaces", id, "")
	if err != nil || strings.TrimSpace(out) != id || !strings.Contains(errOut, "withdrew "+id) {
		t.Fatalf("withdraw: %q %q %v", out, errOut, err)
	}
	// white space only withdraws too, as the daemon reads it
	out, _, err = d.run(t, false, "", "send", "--as", "w", "other")
	if err != nil {
		t.Fatal(err)
	}
	other := strings.TrimSpace(out)
	if _, errOut, err = d.run(t, false, "", "send", "--as", "w", "--replaces", other, "   "); err != nil || !strings.Contains(errOut, "withdrew "+other) {
		t.Fatalf("withdraw with white space: %q %v", errOut, err)
	}
}

func TestInboxLevelsRejectsConflictingFlagsBeforeRegistration(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		t.Error("contacted daemon for incompatible flags")
		return nil, errUsage
	}
	for _, args := range [][]string{
		{"--level", "none"}, {"--thread", "abc"}, {"--wait", "1"},
		{"--limit", "1"}, {"--from", "bob"}, {"--first", "ready"}, {"--after", "abc"},
	} {
		t.Run(args[0], func(t *testing.T) {
			err := run(t.Context(), "inbox", append([]string{"--as", "reader", "--levels"}, args...))
			if exitCode(err) != 2 || !strings.Contains(err.Error(), "--levels") {
				t.Fatalf("with %v: %v", args, err)
			}
		})
	}
}

// Requirements: D9
func TestPipedEditsRequireCompleteNonblankText(t *testing.T) {
	d := newDaemonForCLI(t)
	send := func(atTerminal bool, input string, args ...string) (string, error) {
		t.Helper()
		in, err := os.CreateTemp(t.TempDir(), "stdin")
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if _, err := in.WriteString(input); err != nil {
			t.Fatal(err)
		}
		if _, err := in.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = in
		defer func() { os.Stdin = old }()
		out, _, err := d.run(t, atTerminal, "", "send", append([]string{"--as", "writer"}, args...)...)
		return strings.TrimSpace(out), err
	}
	id, err := send(false, "original\n")
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		es, err := d.s.History(t.Context(), "", "local", "", 10)
		if err != nil || len(es) != 1 || es[0].Text != want {
			t.Fatalf("want %q, got %+v, %v", want, es, err)
		}
	}
	edit := []string{"--replaces", id}
	for _, tc := range []struct {
		terminal bool
		input    string
		args     []string
		want     string
	}{
		{true, "", append(edit, "", ""), "no replacement text"},
		{false, "", append(edit, "--file", "report.txt", ""), "a file goes with"},
		{true, "", edit, "no replacement text"},
		{false, "", edit, "no replacement text"},
		{false, "", append(edit, "-"), "no replacement text"},
		{false, "\n", append(edit, ""), "no replacement text"},
		{false, " \r\n\t", append(edit, "-"), "no replacement text"},
		{false, strings.Repeat("\n", core.MaxBodyBytes+1) + "tail", edit, "exceeds"},
		{false, "prefix" + strings.Repeat("\n", core.MaxBodyBytes) + "tail", nil, "exceeds"},
		{false, "edit\xff", edit, "UTF-8"},
		{false, "", []string{"invalid\xff"}, "UTF-8"},
		{false, "", []string{"--choice", "\xff", "choose"}, "UTF-8"},
	} {
		if _, err := send(tc.terminal, tc.input, tc.args...); exitCode(err) != 2 || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("args %q want %q, got %v", tc.args, tc.want, err)
		}
	}
	check("original")
	// The raw size limit includes the trailing line feeds.
	if _, err := send(false, "é"+strings.Repeat("\n", core.MaxBodyBytes-2), append(edit, "-")...); err != nil {
		t.Fatal(err)
	}
	check("é")
	if _, err := send(false, "piped edit", append(edit, "")...); err != nil {
		t.Fatal(err)
	}
	check("piped edit")
	for _, atTerminal := range []bool{false, true} {
		if atTerminal {
			id, err = send(true, "", "another")
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := send(atTerminal, "", "--replaces", id, ""); err != nil {
			t.Fatal(err)
		}
		tr, err := d.s.Trace(t.Context(), id)
		if err != nil || tr.Reason != store.ReasonWithdrawn {
			t.Fatalf("explicit withdrawal: %s, %v", tr.Reason, err)
		}
	}
}

// Requirements: U2, D9
func TestBlankScopeFlagsFailBeforeRegistration(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		t.Error("contacted daemon with a blank selector")
		return nil, errUsage
	}
	for _, args := range [][]string{
		{"wait", "--room", "", "--wait", "1", "--notify"},
		{"inbox", "--room", "", "--level", "none"},
		{"inbox", "--thread", ""}, {"inbox", "--after", ""}, {"inbox", "--level", ""},
		{"send", "--room", "", "hello"}, {"send", "--reply-to", "", "hello"},
		{"send", "--replaces", "", "hello"}, {"send", "--room=", "hello"},
		{"history", "--room", ""}, {"history", "--before", ""},
		{"search", "--room", "", "needle"},
		{"fetch", "--room", "", "hash"}, {"fetch", "--message", "", "hash"},
		{"inbox", "--room", "   "}, {"wait", "--room", "team", "--room", "", "--wait", "1"},
		{"inbox", "--room", "", "--room", "team"},
		{"wait", "--from", "alice", "--from", " "}, {"wait", "--first", ""},
		{"inbox", "--first", "READY", "--first="}, {"inbox", "--from", ""},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			err := run(t.Context(), args[0], append([]string{"--as", "reader"}, args[1:]...))
			if exitCode(err) != 2 || !strings.Contains(err.Error(), strings.Trim(args[1], "-=")) || !strings.Contains(err.Error(), "blank") {
				t.Fatalf("with %q: %v", args, err)
			}
		})
	}
}
