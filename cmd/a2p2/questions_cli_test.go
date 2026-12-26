package main

import (
	"strings"
	"testing"
)

func TestTheInboxOfThePersonEndsWithTheQuestionsThatWait(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	run := func(terminal bool, args ...string) string {
		t.Helper()
		out, serr, err := d.run(t, terminal, "", args[0], args[1:]...)
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, serr)
		}
		return out
	}
	id := strings.TrimSpace(run(false, "send", "--as", "bot", "--to", "human", "--choice", "yes", "--choice", "no", "Ship it?"))
	for i, want := range []string{"choices: yes | no", "no unread messages"} {
		if out := run(true, "inbox"); !strings.Contains(out, want) || strings.Contains(out, "Ship it?") != (i == 0) ||
			!strings.HasSuffix(out, "\n1 question still waits for your answer: a2p2 doctor --wait 0 lists all, a2p2 reply ID TEXT answers one\n") {
			t.Fatalf("read %d:\n%s", i+1, out)
		}
	}
	if out := run(true, "status"); !strings.Contains(out, "\nquestions 1 waiting for the person") {
		t.Fatalf("status:\n%s", out)
	}
	if out := run(true, "history"); !strings.Contains(out, "choices: yes | no") {
		t.Fatalf("history:\n%s", out)
	}
	run(true, "reply", id[:12], "yes")
	if out := run(true, "inbox") + run(true, "status"); strings.Contains(out, "question") {
		t.Fatalf("after the answer:\n%s", out)
	}
}
