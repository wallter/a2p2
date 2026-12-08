package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
)

// runTop is the top-level run, as main calls it, for commands that need no
// daemon: what it wrote to stderr, and its error.
func runTop(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	old := os.Stderr
	re, we, _ := os.Pipe()
	os.Stderr = we
	done := make(chan string)
	go func() { b, _ := io.ReadAll(re); done <- string(b) }()
	err := run(context.Background(), name, args)
	we.Close()
	os.Stderr = old
	serr := <-done
	re.Close()
	return serr, err
}

// F16: ack takes no note, and says so, and where to say something.
func TestAckWithANoteSaysAckTakesNoneAndPointsToSend(t *testing.T) {
	d := newDaemonForCLI(t)
	_, _, err := d.run(t, false, "", "ack", "--as", "w", "abcd1234", "thanks, done")
	if err == nil || !strings.Contains(err.Error(), "no note") || !strings.Contains(err.Error(), "send --reply-to ID TEXT") {
		t.Fatalf("ack with a note: %v", err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "x"}, "takes no arguments"},
		{[]string{"trace", "a", "b"}, "one message id"},
		{[]string{"confirm", "a", "b"}, "one request id"},
		{[]string{"send", "--as", "w"}, "needs text"},
	} {
		if _, _, err := d.run(t, false, "", c.args[0], c.args[1:]...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// F8: -h of a subcommand gives its arguments and a line of purpose before
// the flags, and install names the harnesses.
func TestSubcommandHelpListsArgumentsPurposeAndHarnesses(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"send", "-h"}, []string{"a2p2 send [flags] TEXT", "Post a message", "Flags:", "-reply-to"}},
		{[]string{"install", "-h"}, []string{"Harnesses: claude, codex, agy, opencode, hermes, pi.", "-dry-run"}},
		{[]string{"uninstall", "-h"}, []string{"Remove what install added", "Harnesses: claude"}},
		{[]string{"trace", "-h"}, []string{"a2p2 trace ID", "-wait"}},
		{[]string{"room", "-h"}, []string{"list [ROOM]", "Invites are a2p2 invite"}},
		{[]string{"net", "check", "-h"}, []string{"a2p2 net check", "-invite"}},
	} {
		serr, err := runTop(t, c.args[0], c.args[1:]...)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		for _, w := range c.want {
			if !strings.Contains(serr, w) {
				t.Errorf("%v: -h lacks %q:\n%s", c.args, w, serr)
			}
		}
	}
}

// F8: a command named like an MCP tool points to the CLI's way.
func TestUnknownCommandsNamedLikeMCPToolsPointToTheCLIEquivalent(t *testing.T) {
	for name, want := range map[string]string{
		"whoami": "a2p2 status", "ask_human": "send --to human@MACHINE", "reply": "send --reply-to ID", "peers": "a2p2 room list ROOM",
	} {
		_, err := runTop(t, name)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	if _, err := runTop(t, "nonsense"); err == nil || !strings.Contains(err.Error(), "run a2p2 help") {
		t.Errorf("nonsense: %v", err)
	}
}
