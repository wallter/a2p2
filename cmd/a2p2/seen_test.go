package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func hintArgs(t *testing.T, hint string) []string {
	t.Helper()
	_, cmdline, ok := strings.Cut(hint, "confirm with: a2p2 ")
	if !ok {
		t.Fatalf("no command in the hint: %q", hint)
	}
	args := strings.Fields(cmdline)
	if len(args) < 2 || args[0] != "seen" {
		t.Fatalf("not a seen command: %q", hint)
	}
	return args[1:]
}

func peekText(t *testing.T, d *daemonForCLI) string {
	t.Helper()
	_, hint, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil {
		t.Fatal(err)
	}
	return hint
}

func TestSeenConfirmsTheVersionAPeekShowedAndNeverANewerOne(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	id := d.mailBob(t, "alice", "first version")
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json")
	var page localapi.InboxResp
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Entries) != 1 || page.Entries[0].Key != id || page.Entries[0].Version == "" {
		t.Fatalf("peek JSON carries the key and version: %q %v", out, err)
	}
	if _, hint, _ := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json"); hint != "" {
		t.Fatalf("a JSON peek wrote a hint: %q", hint)
	}
	first := hintArgs(t, peekText(t, d))
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--replaces", id, "second version"); err != nil {
		t.Fatal(err)
	}
	second := hintArgs(t, peekText(t, d))

	out, _, err = d.run(t, false, "", "seen", first...)
	if exitCode(err) != 1 || !strings.Contains(out, "not confirmed") {
		t.Fatalf("the first output after an edit and a second peek: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "second version") {
		t.Fatalf("the edited message must stay unread: %q %v", out, err)
	}
	if out, _, err = d.run(t, false, "", "seen", second...); err != nil || !strings.Contains(out, "confirmed") {
		t.Fatalf("the command of the latest peek: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || strings.Contains(out, "version") {
		t.Fatalf("after the confirmation: %q %v", out, err)
	}
}

func TestSeenRefusesABareIDAndReportsResultsInInputOrder(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	id := d.mailBob(t, "alice", "shown")
	shown := hintArgs(t, peekText(t, d))
	if _, _, err := d.run(t, false, "", "seen", "--as", "bob", id); exitCode(err) != 2 || !strings.Contains(err.Error(), "KEY@VERSION") {
		t.Fatalf("a bare id: %v", err)
	}
	if _, _, err := d.run(t, false, "", "seen", "--as", "bob"); exitCode(err) != 2 {
		t.Fatalf("no arguments: %v", err)
	}
	other := d.mailBob(t, "alice", "arrived after the peek")
	args := append([]string{"--as", "bob", other + "@1"}, shown...)
	out, _, err := d.run(t, false, "", "seen", args...)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if exitCode(err) != 1 || len(lines) != 2 || !strings.HasPrefix(lines[0], "not confirmed "+other) || !strings.HasPrefix(lines[1], "confirmed "+id) {
		t.Fatalf("results out of order: %q %v", out, err)
	}
}

func TestSeenAgainstADaemonThatAnswersNoResultsFailsAndSaysToRestart(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/seen") {
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"results":[]}`))
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	_, _, err := d.run(t, false, "", "seen", "--as", "bob", "abc@1")
	if err == nil || exitCode(err) == 0 || !strings.Contains(err.Error(), "restart the a2p2 daemon") {
		t.Fatalf("an empty answer to a nonempty request: %v", err)
	}
}

func TestThePeekHintNamesThePersonOrTheLabelAndLeavesOutWhatCannotBeConfirmed(t *testing.T) {
	t.Parallel()
	es := []localapi.Entry{{Key: "k1", Version: "2"}, {Key: "q_abc", Version: "1"}}
	if got := peekHint(es, "human@abcd1234"); !strings.Contains(got, "a2p2 seen --person k1@2") || strings.Contains(got, "q_abc") {
		t.Errorf("person: %q", got)
	}
	if got := peekHint(es, "bob@abcd1234"); !strings.Contains(got, "a2p2 seen --as bob k1@2") {
		t.Errorf("agent: %q", got)
	}
	if got := peekHint(es[1:], "bob@abcd1234"); got != "" {
		t.Errorf("nothing to confirm: %q", got)
	}
}

func TestSeenTakesAtMostAsManyEntriesAsAnInboxPage(t *testing.T) {
	t.Parallel()
	args := make([]string, 201)
	for i := range args {
		args[i] = "k@1"
	}
	if _, err := seenEntries(args); exitCode(err) != 2 {
		t.Fatalf("201 entries: %v", err)
	}
}
