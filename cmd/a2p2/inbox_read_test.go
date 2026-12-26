package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

// threadWorld has a thread of bob with alice and carol in it.
type threadWorld struct {
	d             *daemonForCLI
	alice, carol  string
	bobID, rootID string
}

func world(t *testing.T) *threadWorld {
	t.Helper()
	w := &threadWorld{d: newDaemonForCLI(t)}
	reg := func(label string) string {
		a, err := w.d.s.Register(t.Context(), "test", label, "/w/"+label)
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	w.bobID, w.alice, w.carol = reg("bob"), reg("alice"), reg("carol")
	root, err := w.d.s.Send(t.Context(), node.SendInput{Agent: w.bobID, Room: "local", Text: "root of the thread"})
	if err != nil {
		t.Fatal(err)
	}
	w.rootID = root.ID
	return w
}

func (w *threadWorld) reply(t *testing.T, from, text string, to ...string) {
	t.Helper()
	ids := map[string]string{"alice": w.alice, "carol": w.carol}
	var addr []string
	for _, l := range to {
		addr = append(addr, ids[l])
	}
	if _, err := w.d.s.Send(context.Background(), node.SendInput{Agent: ids[from], Room: "local", Text: text, ReplyTo: w.rootID, To: addr}); err != nil {
		t.Error(err)
	}
}

func TestCLIInboxConfirmsOnlyAfterWritingThePage(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	for _, flags := range [][]string{nil, {"--json"}} {
		d.mailBob(t, "alice", "first body")
		d.mailBob(t, "alice", "second body")
		args := append([]string{"--as", "bob"}, flags...)
		d.brokenOut = true
		if _, _, err := d.run(t, false, "", "inbox", args...); exitCode(err) != 1 {
			t.Fatalf("failed output with %v: want exit 1, got %v", flags, err)
		}
		d.brokenOut = false
		out, _, err := d.run(t, false, "", "inbox", args...)
		if err != nil || !strings.Contains(out, "first body") || !strings.Contains(out, "second body") {
			t.Fatalf("missing mail with %v: %q %v", flags, out, err)
		}
		if flags != nil && !json.Valid([]byte(out)) {
			t.Fatalf("invalid JSON: %q", out)
		}
		out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json")
		var page localapi.InboxResp
		if decode := json.Unmarshal([]byte(out), &page); err != nil || decode != nil || len(page.Entries) != 0 {
			t.Fatalf("after read with %v: %q err=%v decode=%v", flags, out, err, decode)
		}
	}
}

func TestInboxThatFindsNothingExitsZero(t *testing.T) {
	t.Parallel()
	w := world(t)
	for _, args := range [][]string{{"inbox", "--as", "bob"}, {"inbox", "--as", "bob", "--peek"}, {"inbox", "--as", "bob", "--peek", "--first", "DONE"}} {
		out, _, err := w.d.run(t, false, "", args[0], args[1:]...)
		if err != nil || exitCode(err) != 0 || !strings.Contains(out, "no ") {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
}

func TestExitStatusThreeIsOnlyForAWaitThatRanOutAndIsNotTheOthers(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]int{nil: 0, mailwait.ErrRanOut: 3, errUsage: 2, &localapi.Error{User: true, Msg: "x"}: 2, errors.New("boom"): 1} {
		if got := exitCode(err); got != want {
			t.Errorf("%v: %d, want %d", err, got, want)
		}
	}
	if exitWaitRanOut != 3 {
		t.Fatal("the documented status is 3")
	}
}

func TestImmediateThreadContinuesAfterMessageWithoutConfirmingMail(t *testing.T) {
	t.Parallel()
	w := world(t)
	w.reply(t, "alice", "first answer")
	w.reply(t, "carol", "second answer")
	entries, err := w.d.s.Thread(t.Context(), w.bobID, w.rootID, "")
	if err != nil || len(entries) != 3 {
		t.Fatalf("thread: %v, %d entries", err, len(entries))
	}
	read := func(after string) string {
		t.Helper()
		out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--json", "--thread", w.rootID[:12], "--after", after)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	var page localapi.Entries
	if err := json.Unmarshal([]byte(read(entries[1].ID[:12])), &page); err != nil || len(page.Entries) != 1 || page.Entries[0].ID != entries[2].ID {
		t.Fatalf("continuation: %+v, %v", page, err)
	}
	if err := json.Unmarshal([]byte(read(entries[2].ID)), &page); err != nil || len(page.Entries) != 0 {
		t.Fatalf("end: %+v, %v", page, err)
	}
	out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "first answer") || !strings.Contains(out, "second answer") {
		t.Fatalf("unread after continuation: %q, %v", out, err)
	}
	other := w.d.mailBob(t, "alice", "outside the thread")
	out, _, err = w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, "--after", other)
	if exitCode(err) != 2 || out != "" || !strings.Contains(err.Error(), "not in this thread") {
		t.Fatalf("unrelated anchor: %q, %v", out, err)
	}
}

func TestImmediateThreadRefusesIgnoredOptions(t *testing.T) {
	t.Parallel()
	w := world(t)
	for _, pair := range [][]string{{"--room", "team"}, {"--limit", "1"}, {"--from", "bob"}, {"--first", "ready"}} {
		out, _, err := w.d.run(t, false, "", "inbox", "--as", "bob", "--thread", w.rootID, pair[0], pair[1])
		if exitCode(err) != 2 || out != "" || !strings.Contains(err.Error(), pair[0]) {
			t.Errorf("with %v: %q, %v", pair, out, err)
		}
	}
}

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
	if err != nil || strings.Count(out, "note ") != 3 || !strings.Contains(out, "(2 more unread, for you: run a2p2 inbox again to read on)") {
		t.Fatalf("first: %v\n%s", err, out)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "reader", "--room", "team")
	if err != nil || strings.Count(out, "note ") != 2 || strings.Contains(out, "more unread") {
		t.Fatalf("second: %v\n%s", err, out)
	}
}
