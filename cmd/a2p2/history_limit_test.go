package main

import (
	"strings"
	"testing"
)

func TestHistoryTakesLimitAsInboxDoes(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for _, text := range []string{"first", "second"} {
		if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "history", "--room", "team", "--limit", "1")
	if err != nil || !strings.Contains(out, "second") || strings.Contains(out, "first") {
		t.Fatalf("history --limit 1: %q %v", out, err)
	}
}
