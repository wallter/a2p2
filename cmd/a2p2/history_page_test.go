package main

import (
	"strings"
	"testing"
)

func TestHistoryFromOneAuthorInAPageOfBytes(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	send := func(as, text string) {
		t.Helper()
		if _, serr, err := d.run(t, false, "", "send", "--as", as, "--room", "team", text); err != nil {
			t.Fatalf("%q %v", serr, err)
		}
	}
	history := func(args ...string) string {
		t.Helper()
		out, serr, err := d.run(t, false, "", "history", append([]string{"--as", "carol", "--room", "team"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %q %v", args, serr, err)
		}
		return out
	}
	send("alice", "alice-old "+strings.Repeat("a", 600))
	send("alice", "alice-new "+strings.Repeat("a", 600))
	send("bob", "bob-says")

	if out := history("--from", "alice", "-n", "1"); !strings.Contains(out, "alice-new") || strings.Contains(out, "bob-says") {
		t.Fatalf("--from counts only the author's messages:\n%s", out)
	}
	if out := history("--from", "alice", "--from", "bob"); !strings.Contains(out, "alice-old") || !strings.Contains(out, "bob-says") {
		t.Fatalf("--from twice:\n%s", out)
	}
	out := history("--from", "alice", "--max-bytes", "1500")
	if !strings.Contains(out, "alice-new") || strings.Contains(out, "alice-old") || !strings.Contains(out, "add --before ") {
		t.Fatalf("--max-bytes keeps the newest and says how to read on:\n%s", out)
	}
	if out := history("--max-bytes", "0"); !strings.Contains(out, "alice-old") {
		t.Fatalf("0 is no limit:\n%s", out)
	}
}

func TestHistoryHintEscapesRoomAndShowsPlaceholderWhenAbsent(t *testing.T) {
	t.Parallel()
	if got := historyCommand("team\a\n\x1b"); got != `a2p2 history --room team\u{7}\u{a}\u{1b}` {
		t.Errorf("room hint: %q", got)
	}
	if got := historyCommand(""); got != "a2p2 history --room ROOM" {
		t.Errorf("empty room hint: %q", got)
	}
}
