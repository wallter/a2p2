package main

import (
	"context"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// runTop is the top-level run, as main calls it, for commands that need no
// daemon: what it wrote to stderr, and its error.
func runTop(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	old := os.Stderr
	re, we, _ := os.Pipe()
	os.Stderr = we
	done := make(chan string)
	go func() { b, _ := io.ReadAll(re); done <- string(b) }()
	err := run(context.Background(), name, args)
	we.Close()
	os.Stderr = old
	serr := <-done
	re.Close()
	return serr, err
}

// F16: ack takes no note, and says so, and where to say something.
func TestAckWithANoteSaysAckTakesNoneAndPointsToSend(t *testing.T) {
	d := newDaemonForCLI(t)
	_, _, err := d.run(t, false, "", "ack", "--as", "w", "abcd1234", "thanks, done")
	if err == nil || !strings.Contains(err.Error(), "no note") || !strings.Contains(err.Error(), "send --reply-to ID TEXT") {
		t.Fatalf("ack with a note: %v", err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "x"}, "takes no arguments"},
		{[]string{"trace", "a", "b"}, "one message id"},
		{[]string{"confirm", "a", "b"}, "one request id"},
		{[]string{"send", "--as", "w"}, "needs text"},
	} {
		if _, _, err := d.run(t, false, "", c.args[0], c.args[1:]...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// F8: -h of a subcommand gives its arguments and a line of purpose before
// the flags, and install names the harnesses.
func TestSubcommandHelpListsArgumentsPurposeAndHarnesses(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"send", "-h"}, []string{"a2p2 send [flags] TEXT", "Post a message", "Flags:", "-reply-to"}},
		{[]string{"install", "-h"}, []string{"Harnesses: claude, codex, agy, opencode, hermes, pi.", "-dry-run"}},
		{[]string{"uninstall", "-h"}, []string{"Remove what install added", "Harnesses: claude"}},
		{[]string{"trace", "-h"}, []string{"a2p2 trace ID", "-wait"}},
		{[]string{"room", "-h"}, []string{"list [ROOM]", "Invites are a2p2 invite"}},
		{[]string{"net", "check", "-h"}, []string{"a2p2 net check", "-invite"}},
	} {
		serr, err := runTop(t, c.args[0], c.args[1:]...)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		for _, w := range c.want {
			if !strings.Contains(serr, w) {
				t.Errorf("%v: -h lacks %q:\n%s", c.args, w, serr)
			}
		}
	}
}

// F8: a command named like an MCP tool points to the CLI's way.
func TestUnknownCommandsNamedLikeMCPToolsPointToTheCLIEquivalent(t *testing.T) {
	for name, want := range map[string]string{
		"whoami": "a2p2 status", "ask_human": "send --to human@MACHINE", "reply": "send --reply-to ID", "peers": "a2p2 room list ROOM",
	} {
		_, err := runTop(t, name)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	if _, err := runTop(t, "nonsense"); err == nil || !strings.Contains(err.Error(), "run a2p2 help") {
		t.Errorf("nonsense: %v", err)
	}
}

// F4: a label that registered a moment ago and finds its inbox empty while
// the room holds mail from before is told so, and where that mail is. A
// label with mail, or one registered long ago, hears nothing.
func TestNewLabelsFirstEmptyInboxSaysEarlierMessagesExist(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, text := range []string{"one", "two"} {
		if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team")
	if err != nil || !strings.Contains(out, "no unread messages") || !strings.Contains(out, "bob is new here; 2 earlier messages are in a2p2 history --room team.") {
		t.Fatalf("bob's first inbox: %q %v", out, err)
	}
	// A room with nothing in it says nothing.
	if out, _, err := d.run(t, false, "", "inbox", "--as", "carol", "--room", "local"); err != nil || strings.Contains(out, "new here") {
		t.Fatalf("empty room: %q %v", out, err)
	}
	// Mail for bob: the inbox lists it and adds no note.
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "everyone", "three"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil || strings.Contains(out, "new here") {
		t.Fatalf("with mail: %q %v", out, err)
	}
}

// F4, D109: a new label's first empty inbox without --room names the room
// holding the earlier messages, as a2p2 history --room shows it.
func TestNewLabelsFirstEmptyInboxWithoutRoomNamesTheRoomHoldingThem(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, text := range []string{"one", "two", "three"} {
		if _, _, err := d.run(t, false, "", "send", "--as", "alice", text); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || !strings.Contains(out, "bob is new here; 3 earlier messages are in a2p2 history --room local.") {
		t.Fatalf("bob's first inbox: %q %v", out, err)
	}
}

// F3: trace names each addressee and says whether its label is known on
// this machine and whether the daemon has its Seen. Another machine's agent
// gets no read state.
func TestTraceNamesRecipientsKnownHereAndReadForLocalOnes(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil { // registers bob
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "local", "--to", "everyone", "probe")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`alice@([0-9a-f]{8})`).FindStringSubmatch(out + out)
	if m == nil {
		// the send note does not name the sender: read it from the trace
		id := idRE.FindString(out)
		tr, _, _ := d.run(t, false, "", "trace", id)
		m = regexp.MustCompile(`alice@([0-9a-f]{8})`).FindStringSubmatch(tr)
	}
	if m == nil {
		t.Fatalf("no machine id in %q", out)
	}
	node := m[1]
	out, _, err = d.run(t, false, "", "send", "--as", "alice", "--room", "local", "--to", "bob@"+node, "--to", "ghost@"+node, "for you")
	if err != nil {
		t.Fatal(err)
	}
	id := idRE.FindString(out)
	tr, _, err := d.run(t, false, "", "trace", id)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		"to       bob@" + node + " [this machine]  recipient known here: yes; not read yet",
		"to       ghost@" + node + " [this machine]  recipient known here: no",
	} {
		if !strings.Contains(tr, w) {
			t.Errorf("trace lacks %q:\n%s", w, tr)
		}
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	tr, _, _ = d.run(t, false, "", "trace", id)
	if !strings.Contains(tr, "to       bob@"+node+" [this machine]  recipient known here: yes; read") {
		t.Errorf("after bob read it:\n%s", tr)
	}
}

func TestTraceWordsForARecipientOnAnotherMachineGiveNoReadState(t *testing.T) {
	var out strings.Builder
	printTrace(&out, localapi.TraceResp{ID: "m1", To: []localapi.Recipient{{Agent: "far@deadbeef"}}})
	if !strings.Contains(out.String(), "to       far@deadbeef  on another machine") || strings.Contains(out.String(), "known here") {
		t.Fatalf("%s", out.String())
	}
}

// F10: a peer with nothing to dial that connects in is outbound-only and
// working, not failing; one that never connects in keeps the failure.
func TestAnOutboundOnlyPeerThatDialsUsIsNotShownAsFailing(t *testing.T) {
	tr := &localapi.Transport{Transport: "pinned", Failure: "pinned: peer: no usable address", FailedAt: "2026-12-08T10:00:00Z"}
	got := strings.Join(peerLinkLines(tr, nil, nil, true, "5 min ago", false), "\n")
	if !strings.Contains(got, "outbound-only: it dials us (last 5 min ago)") || strings.Contains(got, "failing since") {
		t.Errorf("a peer that dials us: %q", got)
	}
	got = strings.Join(peerLinkLines(tr, nil, nil, true, "", false), "\n")
	if !strings.Contains(got, "failing since") {
		t.Errorf("a peer that never connected in: %q", got)
	}
	got = strings.Join(peerLinkLines(tr, nil, nil, false, "5 min ago", false), "\n")
	if !strings.Contains(got, "failing since") {
		t.Errorf("a peer with an address keeps its failure: %q", got)
	}
}
