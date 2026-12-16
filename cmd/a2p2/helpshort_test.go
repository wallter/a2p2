package main

import (
	"strings"
	"testing"
)

// shortHelpLines is what fits on a screen; shortHelpBytes is what an agent
// pays for reading it.
const (
	shortHelpLines = 24
	shortHelpBytes = 1200
)

func TestHelpStartsShortAndNamesTheRest(t *testing.T) {
	s := helpFor(nil)
	if n := strings.Count(s, "\n"); n > shortHelpLines || len(s) > shortHelpBytes {
		t.Errorf("the short help has %d lines and %d bytes", n, len(s))
	}
	if !strings.Contains(s, "a2p2 help all") || helpFor([]string{"nonsense"}) != s {
		t.Error("the short help does not lead to the rest")
	}
	if helpFor([]string{"all"}) != usage {
		t.Error("help all is not the full list")
	}
	if got := helpFor([]string{"net", "check"}); got != helpHeads["net check"]+"\n" {
		t.Errorf("help net check: %q", got)
	}
}

// Every command the short help names is in the full one too.
func TestTheShortHelpNamesOnlyRealCommands(t *testing.T) {
	for _, l := range strings.Split(shortUsage, "\n") {
		if f := strings.Fields(l); strings.HasPrefix(l, "  a2p2 ") && !strings.Contains(usage, "a2p2 "+f[1]) {
			t.Errorf("a2p2 %s is not in the full help", f[1])
		}
	}
}

// [D109] The room files line of a2p2 help all says what every setting
// does, send and ask too, in the words the room files command itself
// uses (room.go's filesModeWords).
func TestHelpAllDescribesWhatSendAndAskDoForRoomFiles(t *testing.T) {
	for _, w := range []string{
		"send: this machine's agents send files into the room as they send",
		"messages; a file that looks like a secret asks you first; ask: you",
		"are asked before this machine's agents send files into the room",
	} {
		if !strings.Contains(usage, w) {
			t.Errorf("help all lacks %q", w)
		}
	}
}

// Every top-level command in help all shares its synopsis with --help.
// Uninstall appears in the installation notes rather than on its own line.
func TestCommandHelpMatchesSynopsis(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	commands := map[string]bool{"uninstall": true}
	for line := range strings.SplitSeq(usage, "\n") {
		if rest, ok := strings.CutPrefix(line, "  a2p2 "); ok {
			commands[strings.Fields(rest)[0]] = true
		}
	}
	for name := range commands {
		head := helpFor([]string{name})
		got, err := runTop(t, name, "--help")
		if err != nil || !strings.HasPrefix(head, "a2p2 "+name) || !strings.HasPrefix(got, head+"\nFlags:\n") {
			t.Errorf("%s --help: expected command synopsis and flags, got %q, error %v", name, got, err)
		} else if (name == "send" || name == "inbox") && !strings.Contains(got[len(head):], "@everyone") {
			t.Errorf("%s --help flags omit the addressed room post marker", name)
		}
	}
}
