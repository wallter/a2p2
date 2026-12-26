package main

// What a refusal tells to do next is the command of today, typed as help
// writes it.

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

func (d *daemonForCLI) members(t *testing.T, room string) (names []string) {
	t.Helper()
	var r localapi.RoomsResp
	if err := d.cl.Call(t.Context(), "room/list", localapi.RoomListReq{Room: room}, &r); err != nil {
		t.Fatal(err)
	}
	for _, m := range r.Rooms[0].Members {
		names = append(names, m.Name)
	}
	return names
}

func TestAnInviteToABadRoomNameGivesTheRuleAndAsksNothing(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for _, name := range []string{"bad name", "-x", "a/b"} {
		out, serr, err := d.run(t, true, "yes\n", "invite", "--", name)
		if err == nil || !strings.Contains(err.Error(), "letters, digits") || !strings.Contains(err.Error(), "a2p2 invite design") ||
			out != "" || strings.Contains(serr, "Type yes") {
			t.Fatalf("invite %q: %q %q %v", name, out, serr, err)
		}
	}
}

func TestFlagErrorsAreWrittenWithTwoDashes(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"flag needs an argument: -room":                    "flag needs an argument: --room",
		`invalid value "x" for flag -wait: parse error`:    `invalid value "x" for flag --wait: parse error`,
		`invalid boolean value "x" for -json: parse error`: `invalid boolean value "x" for --json: parse error`,
		`invalid value "x" for flag -n: parse error`:       `invalid value "x" for flag -n: parse error`,
		"flag provided but not defined: -nosuch":           "unknown flag --nosuch",
	} {
		if got := flagLine("wait", in); !strings.HasPrefix(got, want+"; ") {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// --json stays with the commands that print an answer.
func TestJSONIsNotAFlagOfTheCommandsThatPrintNoAnswer(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"mcp", "daemon", "hook"} {
		c := newCmd(context.Background(), name)
		if c.fs.Lookup("json") != nil {
			t.Errorf("%s lists --json", name)
		}
		var help strings.Builder
		printFlags(&help, c.fs)
		if strings.Contains(help.String(), "--json") {
			t.Errorf("%s -h: %s", name, help.String())
		}
	}
	for _, name := range []string{"status", "send", "version", "stop"} {
		if newCmd(context.Background(), name).fs.Lookup("json") == nil {
			t.Errorf("%s lost --json", name)
		}
	}
	c := newCmd(context.Background(), "mcp")
	c.fs.SetOutput(io.Discard)
	if err := c.fs.Parse([]string{"--json"}); err == nil {
		t.Error("mcp took --json")
	}
}

// stopsAtRead is a terminal whose person presses Ctrl-C at the question.
type stopsAtRead func()

func (stop stopsAtRead) Read([]byte) (int, error) { stop(); select {} }

func TestRoomRemoveTakesTheNameAndAsksAtOnceAtATerminal(t *testing.T) {
	d := wholeDaemon(t)
	joined := wholeDaemonListening(t, "127.0.0.1:1", func(string) (net.Listener, error) { return nil, errors.New("outbound only") }, `"name":"laptop",`)
	token := d.inviteFor(t, "team")
	if _, serr, err := joined.run(t, true, "yes\n", "join", token, "--no-wait"); err != nil {
		t.Fatalf("%q %v", serr, err)
	}
	if _, serr, err := d.run(t, true, "yes\n", "confirm"); err != nil {
		t.Fatalf("%q %v", serr, err)
	}
	name := "laptop"
	out, serr, err := d.run(t, true, "", "room", "remove", "team", strings.ToUpper(name))
	if err == nil || !strings.Contains(serr, "Approve request q_") || !strings.Contains(serr, "remove machine") {
		t.Fatalf("remove, no answer: %q %q %v", out, serr, err)
	}
	if got := d.members(t, "team"); len(got) != 2 {
		t.Fatalf("removed without a yes: %v", got)
	}
	if qs := d.requests(t); err.Error() != nothingChanged || len(qs) != 0 {
		t.Fatalf("without a yes: %v, and still waits: %v", err, qs)
	}
	stopped, stop := context.WithCancelCause(t.Context())
	d.ctx, d.input = stopped, stopsAtRead(func() { stop(signalled{os.Interrupt}) })
	if _, _, err := d.run(t, true, "", "room", "remove", "team", name); err == nil || len(d.requests(t)) != 0 {
		t.Fatalf("Ctrl-C at the question: %v, and still waits: %v", err, d.requests(t))
	}
	d.ctx, d.input = nil, nil
	out, serr, err = d.run(t, true, "yes\n", "room", "remove", "team", name)
	if err != nil || !strings.Contains(out, "approved") {
		t.Fatalf("remove: %q %q %v", out, serr, err)
	}
	if got := d.members(t, "team"); len(got) != 1 {
		t.Fatalf("still there: %v", got)
	}
	if _, _, err := d.run(t, false, "", "room", "remove", "team", "nobody-here"); err == nil || !strings.Contains(err.Error(), "no member") {
		t.Fatalf("an unknown name: %v", err)
	}
}
