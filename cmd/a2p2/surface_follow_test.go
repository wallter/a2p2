package main

import (
	"errors"
	"context"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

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

func TestAckWithANoteSaysAckTakesNoneAndPointsToSend(t *testing.T) {
	t.Parallel()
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

func TestSubcommandHelpListsArgumentsPurposeAndHarnesses(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"send", "-h"}, []string{"a2p2 send [flags] TEXT", "Post a message", "Flags:", "-reply-to"}},
		{[]string{"reply", "-h"}, []string{"a2p2 reply [flags] ID TEXT", "marking the original handled", "Flags:", "-to"}},
		{[]string{"install", "-h"}, []string{"a2p2 install <claude|codex|agy|opencode|hermes|pi>", "--dry-run"}},
		{[]string{"uninstall", "-h"}, []string{"Remove what install added", "a2p2 uninstall <claude|"}},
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

func TestUnknownCommandsNamedLikeMCPToolsPointToTheCLIEquivalent(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for name, want := range map[string]string{
		"ask_human": "send --to human@MACHINE", "rooms": "a2p2 room list ROOM", "read": "a2p2 inbox",
		"search": "a2p2 history WORD", "upgrade": "run the installer again", "log": "a2p2 history",
		"sned": "did you mean a2p2 send?", "histroy": "did you mean a2p2 history?", "stauts": "did you mean a2p2 status?",
		"nonsense": "run a2p2 help",
	} {
		_, err := runTop(t, name)
		if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	for _, args := range [][]string{{"bogus"}, {"room", "bogus"}} {
		if _, err := runTop(t, "help", args...); !errors.Is(err, errUsage) {
			t.Errorf("help %v: %v, want a usage error", args, err)
		}
	}
}

func TestNewLabelsFirstEmptyInboxSaysEarlierMessagesExist(t *testing.T) {
	t.Parallel()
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

	if out, _, err := d.run(t, false, "", "inbox", "--as", "carol", "--room", "local"); err != nil || strings.Contains(out, "new here") {
		t.Fatalf("empty room: %q %v", out, err)
	}

	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "everyone", "@everyone three"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil || strings.Contains(out, "new here") {
		t.Fatalf("with mail: %q %v", out, err)
	}
}

func TestNewLabelsFirstEmptyInboxWithoutRoomNamesTheRoomHoldingThem(t *testing.T) {
	t.Parallel()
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

func TestTraceNamesRecipientsKnownHereAndReadForLocalOnes(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "local", "--to", "everyone", "probe")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`alice@([0-9a-f]{8})`).FindStringSubmatch(out + out)
	if m == nil {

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
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--replaces", id, "updated"); err != nil {
		t.Fatal(err)
	}
	checkEdit := func(state string) {
		t.Helper()
		tr, _, err := d.run(t, false, "", "trace", id)
		want := "to       bob@" + node + " [this machine]  recipient known here: yes; latest edit " + state
		if err != nil || !strings.Contains(tr, want) || strings.Count(tr, "latest edit") != 1 {
			t.Fatalf("want %q: %s, %v", want, tr, err)
		}
	}
	checkEdit("unconfirmed")
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	checkEdit("confirmed")
}

func TestTraceWordsForARecipientOnAnotherMachineGiveNoReadState(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	printTrace(&out, localapi.TraceResp{ID: "m1", To: []localapi.Recipient{{Agent: "far@deadbeef"}}})
	if !strings.Contains(out.String(), "to       far@deadbeef  on another machine") || strings.Contains(out.String(), "known here") {
		t.Fatalf("%s", out.String())
	}
}
