package main

import (
	"strings"
	"testing"
)

const (
	shortHelpLines = 24
	shortHelpBytes = 1200
)

func TestHelpStartsShortAndNamesTheRest(t *testing.T) {
	t.Parallel()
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

func TestTheShortHelpNamesOnlyRealCommands(t *testing.T) {
	t.Parallel()
	for _, l := range strings.Split(shortUsage, "\n") {
		if f := strings.Fields(l); strings.HasPrefix(l, "  a2p2 ") && !strings.Contains(usage, "a2p2 "+f[1]) {
			t.Errorf("a2p2 %s is not in the full help", f[1])
		}
	}
}

func TestHelpAllDescribesWhatSendAndAskDoForRoomFiles(t *testing.T) {
	t.Parallel()
	for _, w := range []string{
		"send: this machine's agents send files into the room as they send",
		"messages; a file that looks like a secret asks you first; ask: you",
		"are asked before this machine's agents send files into the room",
	} {
		if !strings.Contains(helpHeads["room files"], w) {
			t.Errorf("room files -h lacks %q", w)
		}
	}
}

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
		} else if name == "send" && !strings.Contains(got[len(head):], "@everyone") {
			t.Errorf("%s --help flags omit the addressed room post marker", name)
		}
	}
}
