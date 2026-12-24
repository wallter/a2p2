package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const closingSlack = 300

func mailBobMany(t *testing.T, d *daemonForCLI, n int, body func(int) string) {
	t.Helper()
	registerBob(t, d)
	for i := range n {
		d.mailBob(t, "alice", body(i))
	}
}

func tag(i int) string { return fmt.Sprintf("tag-%02d;", i) }

func unreadOfBob(t *testing.T, d *daemonForCLI) int {
	t.Helper()
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--max-bytes", "32000", "--limit", "200", "--json")
	var page localapi.InboxResp
	if err != nil || json.Unmarshal([]byte(out), &page) != nil {
		t.Fatalf("%s %v", out, err)
	}
	return len(page.Entries) + page.More
}

// only is the id of bob's one unread message.
func (d *daemonForCLI) only(t *testing.T) string {
	t.Helper()
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--json")
	var page localapi.InboxResp
	if json.Unmarshal([]byte(out), &page) != nil || err != nil || len(page.Entries) != 1 {
		t.Fatalf("%q %v", out, err)
	}
	return page.Entries[0].ID
}

func readAllAsBob(t *testing.T, d *daemonForCLI, n int, extra ...string) {
	t.Helper()
	read := map[int]int{}
	left := n
	for calls := 0; left > 0; calls++ {
		if calls > n {
			t.Fatalf("%d still unread after %d calls", left, calls)
		}
		out, _, err := d.run(t, false, "", "inbox", append([]string{"--as", "bob"}, extra...)...)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > node.DefaultInboxBytes+closingSlack {
			t.Fatalf("call %d printed %d bytes; %d unread after it", calls, len(out), unreadOfBob(t, d))
		}
		shown := 0
		for i := range n {
			if c := strings.Count(out, tag(i)); c > 0 {
				read[i]++
				shown++
			}
		}
		if now := unreadOfBob(t, d); now != left-shown || shown == 0 {
			t.Fatalf("call %d printed %d entries, unread went from %d to %d", calls, shown, left, now)
		}
		left -= shown
		if left > 0 && !contains(extra, "--json") {
			want := fmt.Sprintf("(%d more unread, for you: run a2p2 inbox again to read on)\n", left)
			if !strings.HasSuffix(out, want) {
				t.Fatalf("call %d does not end with %q: %q", calls, want, out[max(0, len(out)-200):])
			}
		}
	}
	for i := range n {
		if read[i] != 1 {
			t.Fatalf("message %d was printed %d times", i, read[i])
		}
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestAnAgentsInboxPrintsAPageAndMarksOnlyWhatItPrinted(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		body func(int) string
	}{
		{"two KB", func(i int) string { return tag(i) + strings.Repeat("x", 2000) }},
		{"one line", func(i int) string { return tag(i) + "done" }},
		{"multi line", func(i int) string { return tag(i) + strings.Repeat("\ny", 150) }},
	} {
		for _, mode := range [][]string{nil, {"--json"}} {
			t.Run(c.name+strings.Join(mode, ""), func(t *testing.T) {
				d := newDaemonForCLI(t)
				mailBobMany(t, d, 50, c.body)
				readAllAsBob(t, d, 50, mode...)
			})
		}
	}
}

func TestAnAgentsOneLargeMessageComesCutWithTheCommandThatReadsItWhole(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	mailBobMany(t, d, 1, func(int) string { return "a" + strings.Repeat("\n", 7900) + "z" })
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || len(out) > node.DefaultInboxBytes+closingSlack || !strings.Contains(out, "stays unread until you read it whole") || !strings.Contains(out, "a2p2 inbox --thread ") {
		t.Fatalf("%d bytes, %v: %q", len(out), err, out[max(0, len(out)-400):])
	}
	if n := unreadOfBob(t, d); n != 1 {
		t.Fatalf("%d unread after a cut page, want 1", n)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", d.only(t)); err != nil || !strings.Contains(out, "z\n") {
		t.Fatal(err)
	}
	if n := unreadOfBob(t, d); n != 0 {
		t.Fatalf("%d unread after it was read whole", n)
	}
}

func TestAnAgentUnderAntigravityGetsASmallerPage(t *testing.T) {
	d := newDaemonForCLI(t)
	mailBobMany(t, d, 20, func(i int) string { return tag(i) + strings.Repeat("x", 2000) })
	inShell(t, map[string]string{"ANTIGRAVITY_AGENT": "1"})
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || len(out) > 9500+closingSlack || !strings.Contains(out, tag(0)) {
		t.Fatalf("%d bytes, %v", len(out), err)
	}
}

func TestAnAgentsEmptyInboxIsOneLineWithACountOfWhatItsLevelLeftOut(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--room", "team", "a plain post"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team")
	if err != nil || out != "no unread messages; 1 left out by your level: a2p2 history --skipped --as bob\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAnAgentsPageCountsChoicesAsTheTerminalPrintsThem(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	choices := make([]string, 8)
	for i := range choices {
		choices[i] = fmt.Sprint(i) + strings.Repeat("\x7f", 100)
	}
	for i := range 3 {
		if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "team", Text: tag(i), To: []string{"bob"}, Choices: choices}); err != nil {
			t.Fatal(err)
		}
	}
	inShell(t, map[string]string{"ANTIGRAVITY_AGENT": "1"})
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || len(out) > 9500+closingSlack || !strings.Contains(out, tag(0)) || strings.Contains(out, tag(1)) {
		t.Fatalf("%d bytes, %v", len(out), err)
	}
}
