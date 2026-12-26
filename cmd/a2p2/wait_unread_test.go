package main

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

func TestMailThatTheWaitOfADeadSessionPrintedComesAgain(t *testing.T) {
	d, env, hook := claudeSession(t)
	name := func() {
		t.Helper()
		if _, _, err := d.run(t, false, "", "whoami", "--name", "bob"); err != nil {
			t.Fatal(err)
		}
	}
	name()
	d.mailBob(t, "alice", "zq the job")
	wait := func() string {
		t.Helper()
		out, _, _ := d.run(t, false, "", "wait", "--settle", "0", "--wait", "1")
		return out
	}
	if out := wait(); !strings.Contains(out, "zq the job") {
		t.Fatalf("%q", out)
	}
	env["CLAUDE_CODE_SESSION_ID"], env["CLAUDE_PID"] = "s2", "8"
	t.Setenv("CLAUDE_PID", "8")
	name()
	if got := hook(); !strings.Contains(got, "1 unread in room local for bob") {
		t.Fatalf("the hook of a new session: %q", got)
	}
	if out := wait(); !strings.Contains(out, "zq the job") {
		t.Fatalf("a new session: %q", out)
	}
	if out := wait(); !strings.HasPrefix(out, "no new mail for bob") {
		t.Fatalf("the same session: %q", out)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil || strings.Contains(out, "zq") {
		t.Fatalf("not marked read: %q %v", out, err)
	}
}

func TestAWaitSaysWhatItLeavesUnread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Text: "@everyone stop all deploys"}); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if exitCode(err) != 3 || out != "no new mail for bob (waited 1 s); 1 unread that did not wake you: a2p2 inbox --as bob\n" {
		t.Fatalf("%q %v", out, err)
	}
	if m, err := d.waitJSON(t, "--wait", "1"); exitCode(err) != 3 || m.NoWake != 1 || m.Unread != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	d.mailBob(t, "alice", "a"+strings.Repeat("\n", 7900)+"z") // indented lines pass the page
	for range 2 {                                             // the post first
		out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--settle", "0")
	}
	if err != nil || !strings.Contains(out, "\n(the cut ones stay unread until you read each whole: a2p2 inbox --as bob --thread ID)\n(run a2p2 wait again: it marks the uncut ones read") {
		t.Fatalf("%q %v", out[max(0, len(out)-400):], err)
	}
}

func TestAWaitStartsADaemonThatCrashedButNoneThatWasStopped(t *testing.T) {
	d := newDaemonForCLI(t)
	d.home = t.TempDir()
	d.pace = mailwait.Pace{Retry: 5 * time.Millisecond, RetryCap: 20 * time.Millisecond}
	registerBob(t, d)
	var starts atomic.Int32
	may := make(chan struct{}) // the server of d is this test's until then
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) {
		starts.Add(1)
		<-may
		d.startLocalAPI(t)
		return d.cl, nil
	}
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "0")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(200 * time.Millisecond)
	if n := starts.Load(); n != 0 {
		t.Fatalf("%d starts after a2p2 stop", n)
	}
	close(may)
	if err := os.WriteFile(daemon.SockPath(d.home), nil, 0o600); err != nil { // as a killed daemon leaves it
		t.Fatal(err)
	}
	for i := 0; i < 1000 && starts.Load() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the crash")
	r.finished(t)
	if n := starts.Load(); r.err != nil || n != 1 || !strings.Contains(r.out, "after the crash") {
		t.Fatalf("%d starts, %q %v", n, r.out, r.err)
	}
}
