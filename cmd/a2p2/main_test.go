package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func notCaughtUp(sent *[]localapi.ConfirmReq) func(localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
	return func(q localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
		*sent = append(*sent, q)
		if q.Approve && !q.NotCaughtUpOK {
			return localapi.ConfirmResp{ID: q.ID, State: store.RequestFailed, Reason: node.ReasonNotCaughtUp}, nil, nil
		}
		if !q.Approve {
			return localapi.ConfirmResp{ID: q.ID, State: store.RequestDeclined}, nil, nil
		}
		return localapi.ConfirmResp{ID: q.ID, State: store.RequestApproved}, nil, nil
	}
}

func TestConfirmNotCaughtUpShowsTheRiskAndNeedsASecondYes(t *testing.T) {
	t.Parallel()
	var sent []localapi.ConfirmReq
	var warn bytes.Buffer
	r, _, err := decide(notCaughtUp(&sent), func(string) bool { return true }, &warn, localapi.ConfirmReq{ID: "q", Approve: true})
	if err != nil || r.State != store.RequestApproved || len(sent) != 2 || sent[0].NotCaughtUpOK || !sent[1].NotCaughtUpOK {
		t.Fatalf("approved anyway: %+v %v, sent %+v", r, err, sent)
	}
	if !strings.Contains(warn.String(), node.NotCaughtUpWarning) {
		t.Fatalf("the warning shown: %q", warn.String())
	}
}

func TestConfirmNotCaughtUpWithoutASecondYesDecidesNothing(t *testing.T) {
	t.Parallel()
	var sent []localapi.ConfirmReq
	var warn bytes.Buffer
	if _, _, err := decide(notCaughtUp(&sent), func(string) bool { return false }, &warn, localapi.ConfirmReq{ID: "q", Approve: true}); err == nil || len(sent) != 1 {
		t.Fatalf("without the second yes: %v, sent %+v", err, sent)
	}

	sent = nil
	asked := false
	r, _, err := decide(notCaughtUp(&sent), func(string) bool { asked = true; return true }, &warn, localapi.ConfirmReq{ID: "q"})
	if err != nil || asked || len(sent) != 1 || sent[0].NotCaughtUpOK || r.State != store.RequestDeclined {
		t.Fatalf("decline: %+v %v asked %v sent %+v", r, err, asked, sent)
	}
}

func TestConfirmShowsExactTermsOnceAndInviteDeadline(t *testing.T) {
	t.Parallel()
	q := localapi.Request{
		ID: "q_1", Name: "laptop", NameFrom: node.NameFromMachine, Deadline: "2026-11-24T12:35:00Z",
		Text: "add machine 0123 4567 (laptop) to room team (r_1) as an admin, without earlier history",
	}
	var out bytes.Buffer
	printTerms(&out, q)
	got := out.String()
	if strings.Count(got, q.Text) != 1 || strings.Count(got, "0123 4567") != 1 ||
		!strings.Contains(got, q.ID) || !strings.Contains(got, clock(q.Deadline)) ||
		!strings.Contains(got, "chose its own name") {
		t.Fatalf("request terms shown: %q", got)
	}
}

func TestDoctorSaysWhatWaitsForThePersonAndTheCommandForIt(t *testing.T) {
	t.Parallel()
	var got string
	for _, a := range []localapi.Alert{
		{Kind: node.AlertRequest, ID: "q_1", Room: "r_1", Text: "add machine 0123"},
		{Kind: node.AlertQuestion, ID: "m1", Room: "r_1", Text: "bot@1a2b3c4d asks: Ship?"},
		{Kind: node.AlertNetwork, Text: "networking is on, not listening: busy"},
	} {
		ch := alertCheck(a, map[string]string{"r_1": "team"}[a.Room], false)
		if !ch.OK || !strings.HasPrefix(ch.Info, "warning: ") {
			t.Fatalf("something waiting fails doctor: %+v", ch)
		}
		got += ch.Name + " " + ch.Info + " | " + ch.Fix + "\n"
	}
	for _, want := range []string{"waiting: network warning: networking is on, not listening: busy", "a2p2 net off", "review with a2p2 confirm q_1",
		"warning: team m1 bot@1a2b3c4d asks: Ship?", "a2p2 send --room team --reply-to m1 TEXT"} {
		if !strings.Contains(got, want) {
			t.Fatalf("doctor lines %q lack %q", got, want)
		}
	}
}

func TestDoctorWaitEndsWithTheQuestionThatCame(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "doctor", "--wait", "0")
	if err != nil || !strings.Contains(out, "waiting for you") || !strings.Contains(out, "nothing") {
		t.Fatalf("%q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "bot", "--to", "human", "Ship it?"); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "doctor", "--wait", "10")
	if err != nil || !strings.Contains(out, "waiting: question") || !strings.Contains(out, "Ship it?") || strings.Contains(out, "daemon") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestTraceSaysWhatACopyReportIsInPlainWords(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printTrace(&out, localapi.TraceResp{ID: "m1", Room: "r_1", Saved: true, Reason: store.ReasonLive,
		Copies: []localapi.Copy{{Node: "0123456789abcdef", At: "2026-11-24T12:00:00Z", Member: true}}})
	got := out.String()
	if !strings.Contains(got, copyReportWords) || !strings.Contains(got, "available on this machine") ||
		strings.Contains(got, "same position") {
		t.Fatalf("trace: %q", got)
	}
	out.Reset()
	printTrace(&out, localapi.TraceResp{ID: "m1", ConflictingIDs: []string{"record-a", "record-b"}})
	for _, want := range []string{"same position", "Copy reports cannot tell", "refused record-a", "refused record-b"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in trace %q", want, out.String())
		}
	}
}

func TestCLIErrorsSayWhatToDoWithoutRuleCodes(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"bad invite token: bad_base64 (S2): token": "Paste the whole invite",
		"no such request":                          "a2p2 confirm to list them",
		`"x" is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)`: "human@1a2b3c4d",
	} {
		got := cliError(&localapi.Error{User: true, Msg: in}).Error()
		if !strings.Contains(got, want) || strings.Contains(got, "(S") || strings.Contains(got, "as peers") {
			t.Errorf("%q -> %q, want it to contain %q", in, got, want)
		}
	}
}

func TestAckAlreadyReportedSaysSoAndNamesTheFirstReport(t *testing.T) {
	t.Parallel()
	if got := ackText(localapi.AckResp{Handled: "h1"}); got != "handled, report h1" {
		t.Fatalf("first ack: %q", got)
	}
	if got := ackText(localapi.AckResp{Handled: "h1", Already: true}); got != "already reported handled, report h1" {
		t.Fatalf("repeated ack: %q", got)
	}
}

func TestJSONOutputWritesAngleBracketsAndAmpersandsAsWritten(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := writeJSON(&out, map[string]string{"info": "<a> & b"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"<a> & b"`) || strings.Contains(out.String(), `\u003c`) {
		t.Fatalf("doctor --json: %q", out.String())
	}
}

func TestInstallReportsEndWithANewline(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"register MCP server", "one\ntwo", "done\n"} {
		var out bytes.Buffer
		printReport(&out, in)
		if !strings.HasSuffix(out.String(), "\n") || strings.HasSuffix(out.String(), "\n\n") {
			t.Fatalf("%q printed as %q", in, out.String())
		}
	}
	var out bytes.Buffer
	printReport(&out, "")
	if out.Len() != 0 {
		t.Fatalf("an empty report printed %q", out.String())
	}
}

func TestSendRefusesFlagsThatDoNotGoTogetherBeforeItReadsItsText(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	in, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := in.WriteString("message"); err != nil {
		t.Fatal(err)
	}
	oldIn, oldConnect := os.Stdin, connectDaemon
	defer func() { os.Stdin, connectDaemon = oldIn, oldConnect }()
	os.Stdin = in
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		return nil, errors.New("unexpected daemon startup")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--to", "bob", "--to", "everyone"}, "--to everyone"},
		{[]string{"--replaces", "123456789abc", "--reply-to", "abcdef123456"}, "--replaces"},
		{[]string{"--replaces", "123456789abc", "--choice", "yes"}, "--replaces"},
		{[]string{"--to", "everyone", "--to", "everyone"}, "--to everyone"},
		{[]string{"--file", "report", "--choice", "yes"}, "--choice"},
	} {
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		err := run(t.Context(), "send", append([]string{"--as", "alice", "-"}, tc.args...))
		if exitCode(err) != 2 || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "leave out --to") {
			t.Errorf("%v: want %q, got %v", tc.args, tc.want, err)
		}
		if pos, err := in.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
			t.Errorf("%v consumed stdin: offset %d, %v", tc.args, pos, err)
		}
	}
}

func TestInstallAndUninstallAcceptFlagsOnEitherSideOfTheHarnessName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"install", "uninstall"} {
		for _, args := range [][]string{
			{"claude", "--dry-run"},
			{"--dry-run", "claude"},
			{"--dry-run", "--json", "claude"},
		} {
			c := newCmd(context.Background(), name)
			target, o, err := installArgs(c.fs, name, args)
			if err != nil || target != "claude" || !o.DryRun {
				t.Fatalf("%s %v: %q %+v %v", name, args, target, o, err)
			}
		}
		for _, args := range [][]string{{}, {"claude", "codex"}, {"claude", "--nope"}} {
			c := newCmd(context.Background(), name)
			c.fs.SetOutput(io.Discard)
			if _, _, err := installArgs(c.fs, name, args); !errors.Is(err, errUsage) {
				t.Fatalf("%s %v: want a usage error, got %v", name, args, err)
			}
		}
	}
}

func TestFlagsAfterPositionalArgumentsAreParsed(t *testing.T) {
	t.Parallel()
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	b := fs.Bool("b", false, "")
	s := fs.String("s", "", "")
	n := fs.Int("wait", 0, "")
	for _, tc := range []struct {
		args []string
		pos  []string
		b    bool
		s    string
		n    int
	}{
		{[]string{"invite", "ROOM", "--b"}, []string{"invite", "ROOM"}, true, "", 0},
		{[]string{"ID", "--s", "bob", "--b"}, []string{"ID"}, true, "bob", 0},
		{[]string{"--wait", "5", "--b"}, nil, true, "", 5},
		{[]string{"on", "--wait=3", "ADDR"}, []string{"on", "ADDR"}, false, "", 3},
		{[]string{"-", "--b"}, []string{"-"}, true, "", 0},
		{[]string{"ID", "--", "--b"}, []string{"ID", "--b"}, false, "", 0},
	} {
		*b, *s, *n = false, "", 0
		if err := fs.Parse(permute(fs, tc.args)); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		if strings.Join(fs.Args(), " ") != strings.Join(tc.pos, " ") || *b != tc.b || *s != tc.s || *n != tc.n {
			t.Fatalf("%v: args %q b=%v s=%q wait=%d", tc.args, fs.Args(), *b, *s, *n)
		}
	}
}

func TestTrailingFlagCannotConsumeTheSeparator(t *testing.T) {
	t.Parallel()
	textArgs := func(fs *flag.FlagSet, args []string) []string {
		args, _ = reorder(fs, args, func(string, bool) bool { return true })
		return args
	}
	for _, reorderArgs := range []func(*flag.FlagSet, []string) []string{permute, textArgs} {
		for _, args := range [][]string{{"--room"}, {"text", "--room"}} {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.String("room", "", "")
			if err := fs.Parse(reorderArgs(fs, args)); err == nil || !strings.Contains(err.Error(), "needs an argument") {
				t.Fatalf("with %q: %v", args, err)
			}
		}
	}
}

func TestUIPrintOnlyPrintsTheAddressAndOpensNothing(t *testing.T) {
	t.Parallel()
	const url = "http://127.0.0.1:7777/#c=0123abcd"
	for _, tc := range []struct {
		printOnly bool
		opened    bool
	}{{true, false}, {false, true}} {
		var out, note bytes.Buffer
		opened := false
		if err := showUI(&out, &note, url, tc.printOnly, false, func(u string) error { opened = u == url; return nil }); err != nil {
			t.Fatal(err)
		}
		if out.String() != url+"\n" {
			t.Errorf("--print=%v printed %q", tc.printOnly, out.String())
		}
		if !strings.Contains(note.String(), "once, within 30 seconds") || strings.Contains(note.String(), "a2p2 stop") {
			t.Errorf("note %q", note.String())
		}
		if opened != tc.opened {
			t.Errorf("--print=%v: opened=%v, want %v", tc.printOnly, opened, tc.opened)
		}
	}
}

func TestUISaysWhenTheBrowserCouldNotBeOpened(t *testing.T) {
	t.Parallel()
	const url = "http://127.0.0.1:7777/#c=0123abcd"
	var out, note bytes.Buffer
	err := showUI(&out, &note, url, false, false, func(string) error { return errors.New("xdg-open: exit status 3") })
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "address printed above") || out.String() != url+"\n" {
		t.Fatalf("a failed open: err %v, printed %q", err, out.String())
	}
	if err := showUI(io.Discard, io.Discard, url, false, false, func(string) error { return nil }); err != nil {
		t.Fatalf("an open that works: %v", err)
	}
}

func TestUIOverSSHPrintsTheAddressAndOpensNothing(t *testing.T) {
	const url = "http://127.0.0.1:7777/#c=0123abcd"
	d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: version, UIURL: func() string { return url }})
	old := openURL
	t.Cleanup(func() { openURL = old })
	opened := 0
	openURL = func(string) error { opened++; return nil }
	inShell(t, map[string]string{"SSH_CONNECTION": "10.0.0.2 50000 10.0.0.3 22"})
	out, serr, err := d.run(t, true, "", "ui")
	if err != nil || out != url+"\n" || opened != 0 || !strings.Contains(serr, "ssh -L 7777:127.0.0.1:7777") {
		t.Fatalf("over SSH: out %q, stderr %q, opened %d, %v", out, serr, opened, err)
	}
	if out, serr, err := d.run(t, true, "", "ui", "--print"); err != nil || out != url+"\n" || !strings.Contains(serr, "ssh -L 7777:127.0.0.1:7777") {
		t.Fatalf("--print over SSH: out %q, stderr %q, %v", out, serr, err)
	}
	inShell(t, nil)
	if out, _, err := d.run(t, true, "", "ui"); err != nil || out != url+"\n" || opened != 1 {
		t.Fatalf("at a local terminal: out %q, opened %d, %v", out, opened, err)
	}
}

func TestUIPrintRefusesJSON(t *testing.T) {

	err := run(context.Background(), "ui", []string{"--print", "--json"})
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "--json") {
		t.Fatalf("a2p2 ui --print --json: %v", err)
	}
}

func TestUIPrintIsAFlagOfUIOnly(t *testing.T) {
	if err := run(context.Background(), "status", []string{"--print"}); err == nil {
		t.Fatal("a2p2 status --print should be refused")
	}
}

func TestMCPToolNameIsNotACommandButPointsAtTheCLIEquivalent(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	err := run(context.Background(), "ask_human", []string{"hi"})
	if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "send --to human@MACHINE") {
		t.Fatalf("a2p2 ask_human: %v", err)
	}
	if err := run(context.Background(), "nosuchcommand", nil); !strings.Contains(err.Error(), "run a2p2 help") {
		t.Fatalf("a2p2 nosuchcommand: %v", err)
	}
}

func TestAnUnknownFlagIsAnsweredInOneLineNamingIt(t *testing.T) {
	for _, name := range []string{"history", "status", "room", "ack", "install"} {
		err := run(context.Background(), name, []string{"--lines", "5"})
		want := "unknown flag --lines; a2p2 " + name + " -h lists its flags"
		if err == nil || !errors.Is(err, errUsage) || errorText(err) != want {
			t.Errorf("%s --lines 5: %v, want %q", name, err, want)
		}
	}
	err := run(context.Background(), "history", []string{"-n", "many"})
	if err == nil || !strings.HasPrefix(errorText(err), "invalid value \"many\" for flag -n") || strings.Contains(errorText(err), "\n") {
		t.Errorf("bad value: %v", err)
	}
}

func TestAFlagErrorOfNetCheckPointsToNetCheckHelp(t *testing.T) {
	err := run(context.Background(), "net", []string{"check", "--typo"})
	if want := "unknown flag --typo; a2p2 net check -h lists its flags"; err == nil || errorText(err) != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestASecondPromptAfterInputEndedIsRefusedWithoutReading(t *testing.T) {
	t.Parallel()
	c := &cmd{ctx: t.Context(), in: bufio.NewReader(&ttyEOF{in: "yes"}), errOut: io.Discard}
	if got := c.ask("first? "); got != "yes" {
		t.Fatalf("first answer %q", got)
	}
	done := make(chan string, 1)
	go func() { done <- c.ask("second? ") }()
	select {
	case got := <-done:
		if got != "" {
			t.Fatalf("second answer %q, want a refusal", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the second prompt waited for input")
	}
}

type ttyEOF struct {
	in    string
	ended bool
}

func (r *ttyEOF) Read(p []byte) (int, error) {
	if r.in != "" {
		n := copy(p, r.in)
		r.in = r.in[n:]
		return n, nil
	}
	if !r.ended {
		r.ended = true
		return 0, io.EOF
	}
	select {}
}

func TestHelpOnASubcommandSucceedsAfterListingItsFlags(t *testing.T) {
	for _, args := range [][]string{{"invite", "-h"}, {"-h"}} {
		for _, name := range []string{"room", "net", "history"} {
			if name != "room" && args[0] == "invite" {
				continue
			}
			if err := run(context.Background(), name, args); err != nil {
				t.Errorf("%s %v: %v", name, args, err)
			}
		}
	}
}

func TestCommandsRefuseUnusedArgumentsWithTheirUsageLine(t *testing.T) {
	t.Setenv("A2P2_HOME", t.TempDir())
	for _, c := range []struct {
		name string
		args []string
	}{
		{"daemon", []string{"extra"}},
		{"stop", []string{"extra"}},
		{"mcp", []string{"extra"}},
		{"version", []string{"extra"}},
		{"doctor", []string{"extra"}},
		{"inbox", []string{"extra"}},
		{"ui", []string{"extra"}},
		{"history", []string{"one", "two"}},
	} {
		err := run(context.Background(), c.name, c.args)
		if err == nil || !errors.Is(err, errUsage) {
			t.Errorf("a2p2 %s %v: %v, want a usage error", c.name, c.args, err)
		}
	}
}

func TestAskYesTakesYOrYesInAnyCaseAndSaysWhenNoAnswerCame(t *testing.T) {
	t.Parallel()
	var stderr strings.Builder
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"y\n", true}, {"Y\n", true}, {"yes\n", true}, {"YES\n", true}, {"  Yes  \n", true},
		{"n\n", false}, {"no\n", false}, {"maybe\n", false}, {"yeah\n", false}, {"\n", false},
	} {
		c := &cmd{ctx: t.Context(), in: bufio.NewReader(strings.NewReader(tc.in)), errOut: &stderr}
		if got := c.askYes("Type yes: "); got != tc.want {
			t.Errorf("askYes(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	c := &cmd{ctx: t.Context(), in: bufio.NewReader(strings.NewReader("")), errOut: &stderr}
	if got := c.askYes("Type yes: "); got {
		t.Error("an ended input answered yes")
	}
	if !strings.Contains(stderr.String(), "no answer: nothing changed") {
		t.Errorf("stderr %q", stderr.String())
	}
}

func TestTerminalRefusalsNameTheCommandThePersonRuns(t *testing.T) {
	inShell(t, nil)
	d := newDaemonForCLI(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"net", "on"}, "a2p2 net on"},
		{[]string{"net", "on", "127.0.0.1:7423"}, "a2p2 net on 127.0.0.1:7423"},
		{[]string{"net", "off"}, "a2p2 net off"},
		{[]string{"confirm", "q_1"}, "a2p2 confirm q_1"},
		{[]string{"room", "leave", "team"}, "a2p2 room leave team"},
	} {
		_, _, err := d.run(t, false, "", c.args[0], c.args[1:]...)
		if err == nil || !strings.Contains(err.Error(), "only a person can do this, at a terminal; ask yours to run: "+c.want) {
			t.Errorf("a2p2 %v: %v", c.args, err)
		}
	}

	a, b := wholeDaemon(t), wholeDaemon(t)
	out, _, err := a.run(t, true, "yes\n", "invite", "design")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.run(t, true, "yes\n", "net", "on"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.run(t, false, "", "join", strings.TrimSpace(out)); err == nil ||
		!strings.Contains(err.Error(), "ask yours to run: a2p2 join, and paste the invite") ||
		strings.Contains(err.Error(), "a2p2:") {
		t.Fatalf("join: %v", err)
	}
}

func TestFailedOutputDoesNotClaimToShowAReportOrOpenThePage(t *testing.T) {
	t.Parallel()
	if err := printReport(refusedStatusOutput{}, "done"); exitCode(err) != 1 {
		t.Fatalf("install report: %v", err)
	}
	for _, printOnly := range []bool{true, false} {
		var note bytes.Buffer
		err := showUI(refusedStatusOutput{}, &note, "http://localhost/", printOnly, false, func(string) error {
			t.Fatal("browser started after the address failed to print")
			return nil
		})
		if exitCode(err) != 1 || note.Len() != 0 {
			t.Fatalf("printOnly=%t: note %q, error %v", printOnly, note.String(), err)
		}
	}
}
