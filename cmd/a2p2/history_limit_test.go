package main

import (
	"errors"
	"strings"
	"testing"
)

// One flag gives the number, and history reads every room unless one is named.
func TestHistoryReadsEveryRoomAndTakesTheNumberWithN(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for _, text := range []string{"first", "second"} {
		if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "history", "-n", "1")
	if err != nil || !strings.Contains(out, "second") || strings.Contains(out, "first") {
		t.Fatalf("history -n 1: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bot", "at home"); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "history")
	for _, want := range []string{"first", "second", "at home", "[room:team]", "[room:local]"} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("history of every room lacks %q: %q %v", want, out, err)
		}
	}
	// --before goes on from a message, whichever room it is in.
	older, _, err := d.run(t, false, "", "history", "-n", "1", "--before", idOf(t, out, "at home"))
	if err != nil || !strings.Contains(older, "second") || strings.Contains(older, "at home") {
		t.Fatalf("history --before across rooms: %q %v", older, err)
	}
	if _, _, err = d.run(t, false, "", "history", "--limit", "1"); !errors.Is(err, errUsage) {
		t.Fatalf("history --limit: %v", err)
	}
	if got := flagLine("history", "flag provided but not defined: -limit"); got != "give the number with -n N" {
		t.Fatalf("history --limit says %q", got)
	}
}

// idOf is the id that history printed under the message with this text.
func idOf(t *testing.T, history, text string) string {
	t.Helper()
	_, after, ok := strings.Cut(history, text)
	_, after, found := strings.Cut(after, "\n    id ")
	id, _, _ := strings.Cut(after, "\n")
	if !ok || !found {
		t.Fatalf("no id of %q in %q", text, history)
	}
	return id
}

func TestAnEmptyHistoryNamesWhatWasRead(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for args, want := range map[string]string{"--room team": "No messages in room team.", "": "No messages in any room."} {
		out, _, err := d.run(t, false, "", "history", strings.Fields(args)...)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("history %s: %q %v", args, out, err)
		}
	}
}
