package main

import (
	"errors"
	"strings"
	"testing"
)

func TestHelpOfACommandShowsEveryEntryThatBeginsWithIt(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for what, want := range map[string][]string{
		"allow":  {"a2p2 allow setup", "a2p2 allow remote", "a2p2 allow device"},
		"remote": {"a2p2 remote [sessions", "a2p2 remote door"},
		"net":    {"a2p2 net on", "a2p2 net off", "a2p2 net check"},
		"room":   {"a2p2 room list", "a2p2 room leave", "Invites are a2p2 invite"},
	} {
		got := helpFor(strings.Fields(what))
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("help %s lacks %q:\n%s", what, w, got)
			}
		}
		if h, err := runTop(t, what, "-h"); err != nil || !strings.HasPrefix(h, got+"\nFlags:\n") {
			t.Errorf("%s -h differs from help %s: %v\n%s", what, what, err, h)
		}
	}
	if got := helpFor([]string{"allow", "remote"}); !strings.HasPrefix(got, "a2p2 allow remote") || strings.Contains(got, "allow device") {
		t.Errorf("help allow remote:\n%s", got)
	}
}

func TestAWronglyWrittenCommandSaysWhatIsWrongAndListsTheWaysOnePerLine(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	for _, c := range []struct{ name, args, says, way string }{
		{"allow", "", "needs one of setup, remote", "\n  a2p2 allow device"},
		{"allow", "give", "no a2p2 allow give", "\n  a2p2 allow remote"},
		{"allow", "setup", "needs --room ROOM, or --join", "\n  a2p2 allow setup --join --from ID"},
		{"allow", "setup --join --room team", "do not go together", "\n  a2p2 allow setup --room ROOM"},
		{"allow", "device --computer x", "--computer does not go with a2p2 allow device", "\n  a2p2 allow device"},
		{"allow", "list x", `does not take "x"`, "\n  a2p2 allow list"},
		{"remote", "door on", "needs --origin", "\n  a2p2 remote door [on"},
		{"net", "", "needs on or off", "\n  a2p2 net off"},
		{"room", "bogus", "needs one of these", "\n  a2p2 room leave ROOM"},
	} {
		_, _, err := d.run(t, true, "", c.name, strings.Fields(c.args)...)
		if !errors.Is(err, errUsage) {
			t.Errorf("%s %s: %v", c.name, c.args, err)
			continue
		}
		if got := errorText(err); !strings.Contains(got, c.says) || !strings.Contains(got, c.way) {
			t.Errorf("%s %s:\n%s", c.name, c.args, got)
		}
	}
	if got := errorText(misused("allow", "there is no a2p2 allow %s", "a\n\x1b[2J")); strings.Contains(got, "a\n") || strings.Contains(got, "\x1b") {
		t.Errorf("what was typed is not escaped:\n%q", got)
	}
}
