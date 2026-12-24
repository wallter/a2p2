package main

import (
	"encoding/json"
	"net/http"
	"slices"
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

func TestThePeekHintUsesShortIDsAndNamesAVersionOnlyForAnEditedMessage(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	plain, edited := d.mailBob(t, "alice", "plain"), d.mailBob(t, "alice", "to be edited")
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--replaces", edited, "edited"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json")
	var page localapi.InboxResp
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Entries) != 2 {
		t.Fatalf("%q %v", out, err)
	}
	args := hintArgs(t, peekText(t, d))
	want := []string{"--as", "bob", plain[:12], edited[:12] + "@" + page.Entries[1].Version[:12]}
	if !slices.Equal(args, want) {
		t.Fatalf("%v, want %v", args, want)
	}
	// A bare id is the message as first sent, never its edit.
	if out, _, err := d.run(t, false, "", "seen", "--as", "bob", edited[:12]); exitCode(err) != 1 || !strings.Contains(out, "changed after it was shown") {
		t.Fatalf("a bare id of an edited message: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "seen", args...); err != nil || out != "confirmed "+plain[:12]+"\nconfirmed "+edited[:12]+"\n" {
		t.Fatalf("the printed command: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || strings.Contains(out, "plain") || strings.Contains(out, "edited") {
		t.Fatalf("after it: %q %v", out, err)
	}

	// Notices of an edit and a withdrawal are confirmed the same way.
	for _, change := range [][]string{{"--replaces", plain, "changed"}, {"--replaces", edited, ""}} {
		if _, _, err := d.run(t, false, "", "send", append([]string{"--as", "alice"}, change...)...); err != nil {
			t.Fatal(err)
		}
	}
	args = hintArgs(t, peekText(t, d))
	if len(args) != 4 || len(args[2]) != 12 || len(args[3]) != 12 {
		t.Fatalf("notices: %v", args)
	}
	if out, _, err := d.run(t, false, "", "seen", args...); err != nil {
		t.Fatalf("the notices: %q %v", out, err)
	}
	if hint := peekText(t, d); hint != "" {
		t.Fatalf("still unread: %q", hint)
	}
}

func TestSeenTakesABareIDOnlyIfShownAndReportsResultsInInputOrder(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	id := d.mailBob(t, "alice", "shown")
	shown := hintArgs(t, peekText(t, d))
	for _, bad := range [][]string{{}, {"@" + id}, {id + "@"}, {id[:8]}} {
		if _, _, err := d.run(t, false, "", "seen", append([]string{"--as", "bob"}, bad...)...); exitCode(err) != 2 {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	other := d.mailBob(t, "alice", "arrived after the peek")
	args := append([]string{"--as", "bob", other}, shown[2:]...)
	out, _, err := d.run(t, false, "", "seen", args...)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if exitCode(err) != 1 || len(lines) != 2 || !strings.HasPrefix(lines[0], "not confirmed "+other) || lines[1] != "confirmed "+id[:12] {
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

func TestAMessageCutByAPageIsMarkedOnlyOnceItWasPrintedWhole(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"inbox", "history"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDaemonForCLI(t)
			mailBobMany(t, d, 1, func(int) string { return "a" + strings.Repeat("\n", 7900) + "z" })
			id := d.only(t)
			args := []string{"--as", "bob"}
			if name == "inbox" {
				args = append(args, "--thread", id)
			}
			if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
				t.Fatal(err)
			}
			if out, _, err := d.run(t, false, "", "seen", "--as", "bob", id); exitCode(err) != 1 || !strings.Contains(out, "only the start") {
				t.Fatalf("seen of a cut message: %q %v", out, err)
			}
			d.brokenOut = true
			_, _, err := d.run(t, false, "", name, args...)
			d.brokenOut = false
			if n := unreadOfBob(t, d); err == nil || n != 1 {
				t.Fatalf("%d unread after an output that nobody got (%v)", n, err)
			}
			if _, _, err := d.run(t, false, "", name, args...); err != nil {
				t.Fatal(err)
			}
			if n := unreadOfBob(t, d); n != 0 {
				t.Fatalf("%d unread after it was printed whole", n)
			}
		})
	}
}

func TestAPeekGivesNoCommandToConfirmACutMessage(t *testing.T) {
	t.Parallel()
	if got := peekHint([]localapi.Entry{{Key: "k1", Version: "k1", TextCut: 5}}, "bob"); got != "" {
		t.Fatalf("%q", got)
	}
}
