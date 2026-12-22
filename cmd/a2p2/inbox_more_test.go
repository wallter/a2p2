package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestInboxSaysHowManyMoreAreUnreadWhenItsLimitLeftSomeOut(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "reader", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", "--to", "reader", fmt.Sprint("note ", i)); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "reader", "--room", "team", "--limit", "3")
	if err != nil || strings.Count(out, "note ") != 3 || !strings.Contains(out, "(2 more unread, for you: run the same command again to read them)") {
		t.Fatalf("first: %v\n%s", err, out)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "reader", "--room", "team")
	if err != nil || strings.Count(out, "note ") != 2 || strings.Contains(out, "more unread") {
		t.Fatalf("second: %v\n%s", err, out)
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
