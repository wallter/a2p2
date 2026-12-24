package main

import (
	"strings"
	"testing"
)

func TestReplyAllOnTheCommandLineNamesTheSilentAddressees(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "carol"); err != nil {
		t.Fatal(err)
	}
	id, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "bob", "--to", "carol", "question")
	if err != nil {
		t.Fatal(err)
	}
	id = strings.TrimSpace(id)
	if _, _, err := d.run(t, false, "", "reply", "--as", "bob", "--all", "--to", "alice", id, "x"); exitCode(err) != 2 {
		t.Fatalf("--all with --to: %v", err)
	}
	_, serr, err := d.run(t, false, "", "reply", "--as", "bob", "--all", id, "answer")
	if err != nil || !strings.Contains(serr, "to alice@") || !strings.Contains(serr, "carol@") {
		t.Fatalf("%q %v", serr, err)
	}
	// alice has bob's answer waiting, and hears of it when she next sends.
	_, serr, err = d.run(t, false, "", "send", "--as", "alice", "--to", "carol", "more")
	if err != nil || !strings.Contains(serr, "1 new unread, newest from bob@") {
		t.Fatalf("%q %v", serr, err)
	}
}
