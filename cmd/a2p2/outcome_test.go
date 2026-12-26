package main

// What a command says when it fails or is stopped in the middle.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/wire"
)

func TestARefusalKeepsWhatTheCommandSaysAroundIt(t *testing.T) {
	t.Parallel()
	refused := &localapi.Error{User: true, Code: node.ErrorNotFound, Msg: "no such request"}
	c := newCmd(t.Context(), "invite")
	err := c.outcome(fmt.Errorf("stopped waiting: %w. The invite stays valid", refused))
	if want := "stopped waiting: no request with that ID is waiting. Run a2p2 confirm to list them. The invite stays valid"; err.Error() != want {
		t.Errorf("%q, want %q", err, want)
	}
	if errorCode(err) != node.ErrorNotFound || exitStatus(err) != 1 {
		t.Errorf("code %s, exit %d", errorCode(err), exitStatus(err))
	}
	if err := c.outcome(waitFailed{refused}); !errors.As(err, new(waitFailed)) {
		t.Errorf("the statuses of a2p2 wait are lost: %#v", err)
	}
}

func TestASendToAComputerThatDoesNotAnswerNamesItsReference(t *testing.T) {
	inShell(t, nil)
	d := besideAnother(t, &anotherStudio{result: func(string) string { return "{" }}, func() []remote.Known {
		return []remote.Known{{ID: strings.Repeat("b", 64), Name: "studio"}}
	})
	_, _, err := d.run(t, true, "", "remote", "send", "studio", "--client-ref", "k1", "hi")
	err = newCmd(t.Context(), "remote").outcome(err)
	if err == nil || !strings.Contains(err.Error(), "repeat the command with --client-ref k1") || strings.Contains(err.Error(), "..") {
		t.Fatalf("%v", err)
	}
}

// stoppedAt is a daemon whose person presses Ctrl-C while it answers call.
func stoppedAt(t *testing.T, call string, info localapi.Info) *daemonForCLI {
	t.Helper()
	ctx, stop := context.WithCancelCause(context.Background())
	d := newDaemonForCLIInfo(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, call) {
				_, _ = io.Copy(io.Discard, r.Body)
				stop(signalled{os.Interrupt})
				<-r.Context().Done()
				return
			}
			h.ServeHTTP(w, r)
		})
	}, info)
	d.ctx = ctx
	return d
}

func TestASignalInTheMiddleOfACallIsNoFaultOfTheDaemon(t *testing.T) {
	inShell(t, nil)
	studio := remote.NewComputers(t.Context(), &anotherStudio{result: func(string) string { return `{"may":["see"]}` }}, func() []remote.Known {
		return []remote.Known{{ID: strings.Repeat("b", 64), Name: "studio"}}
	})
	for _, r := range []struct {
		call string
		args []string
		said string
	}{
		{"/history", []string{"history"}, "did not finish"},
		{"/remote/ask", []string{"remote"}, nothingChanged},
		{"/remote/ask", []string{"remote", "send", "studio", "--client-ref", "k1", "hi"}, "--client-ref k1"},
	} {
		d := stoppedAt(t, r.call, localapi.Info{Version: "t", Computers: studio})
		out, _, err := d.run(t, true, "", r.args[0], r.args[1:]...)
		err = newCmd(d.ctx, r.args[0]).outcome(err)
		if exitStatus(err) != 130 || !strings.HasPrefix(err.Error(), "stopped; ") || !strings.Contains(err.Error(), r.said) || out != "" {
			t.Errorf("%v: exit %d, %v, %q", r.args, exitStatus(err), err, out)
		}
	}
	// The wait of trace ends with the plain error of the context.
	ctx, stop := context.WithCancelCause(context.Background())
	stop(signalled{syscall.SIGTERM})
	c := newCmd(ctx, "trace")
	if err := c.outcome(ctx.Err()); exitStatus(err) != 143 {
		t.Errorf("trace --wait: %v", err)
	}
	other := errors.New("disk full")
	if err := c.outcome(other); err != other {
		t.Errorf("a failure of its own became %v", err)
	}
	if err := c.outcome(nil); err != nil {
		t.Errorf("done before the signal: %v", err)
	}
}

func TestAStoppedJoinSaysWhetherItWasSent(t *testing.T) {
	joining := func(state string, noWait bool) error {
		ctx, stop := context.WithCancelCause(context.Background())
		defer stop(nil)
		c := newCmd(ctx, "join")
		c.errOut = io.Discard
		return waitJoin(c, noWait, func(_ int64, o *localapi.AcceptResp) ([]byte, error) {
			if !noWait {
				stop(signalled{os.Interrupt})
			}
			if state == wire.JoinStateAccepted {
				return nil, fmt.Errorf("a2p2 daemon not reachable: %w", context.Cause(ctx))
			}
			o.State, o.RetryMS = state, 42000
			return nil, nil
		}, func(localapi.AcceptResp) string { return "" })
	}
	if err := joining(wire.JoinStateAccepted, false); exitStatus(err) != 130 || !strings.Contains(err.Error(), "the daemon keeps checking") {
		t.Errorf("while it waits: %d %v", exitStatus(err), err)
	}
	if err := joining(node.JoinLimited, false); exitStatus(err) != 130 || !strings.Contains(err.Error(), "not sent yet; run a2p2 join again") {
		t.Errorf("while it is put off: %d %v", exitStatus(err), err)
	}
	if err := joining(node.JoinLimited, true); errorCode(err) != node.ErrorRateLimited || !strings.Contains(err.Error(), "again in 42s") {
		t.Errorf("--no-wait: %v", err)
	}
}

func TestInviteSaysOnceThatItsDaemonIsGoneAndEndsWithTheInvite(t *testing.T) {
	old := invitePoll
	invitePoll = time.Millisecond
	t.Cleanup(func() { invitePoll = old })
	d := newDaemonForCLI(t)
	d.srv.Close()
	c := newCmd(t.Context(), "invite")
	var said strings.Builder
	c.errOut = &said
	inv := localapi.InviteResp{Token: "a2p2:x", Expires: time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)}
	err := within(t, "the wait", func() error { return c.awaitJoiner(d.cl, inv) })
	if err == nil || !strings.Contains(err.Error(), "the invite has expired") || strings.Count(said.String(), "does not answer") != 1 {
		t.Fatalf("%v\n%s", err, said.String())
	}
}

func TestLeavingTheQuestionOfAnInviteNamesTheRequest(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancelCause(context.Background())
	stop(signalled{os.Interrupt})
	c := newCmd(ctx, "invite")
	c.errOut = io.Discard
	if err := c.outcome(decideOrLater(c, nil, localapi.Request{ID: "q_1"})); exitStatus(err) != 130 || !strings.Contains(err.Error(), "a2p2 confirm q_1") {
		t.Fatalf("%v", err)
	}
}

func TestHistorySaysThatAnOlderDaemonMayNotReadEveryRoom(t *testing.T) {
	old := version
	version = "v0.25.0"
	t.Cleanup(func() { version = old })
	for daemon, want := range map[string]bool{"v0.24.0": true, "v0.25.0": false} {
		d := newDaemonForCLIInfo(t, nil, localapi.Info{Version: daemon})
		for _, args := range [][]string{nil, {"--room", "team"}} {
			_, serr, err := d.run(t, true, "", "history", args...)
			if err != nil || strings.Contains(serr, "Run a2p2 stop") != (want && args == nil) {
				t.Errorf("daemon %s, %v: %q %v", daemon, args, serr, err)
			}
		}
	}
}

func TestTheFixOfAListenerFollowsItsFault(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"not listening: listen tcp 0.0.0.0:7423: bind: address already in use":            "stop the program that has the port",
		"not listening: listen tcp 192.0.2.9:7423: bind: cannot assign requested address": "the address is not one of this computer",
		"not listening: listen tcp :80: bind: permission denied":                          "choose another address",
	} {
		if got := networkFix(reason); !strings.HasPrefix(got, want) || !strings.Contains(got, "a2p2 net on ADDR") {
			t.Errorf("%s: %s", reason, got)
		}
	}
}

func TestMessagesOfAnotherComputerAreNotOfThisMachine(t *testing.T) {
	t.Parallel()
	e := localapi.Entry{Kind: "message", ID: "0123456789ab", From: "bot@bbbbbbbb", Text: "hi", FromThisMachine: true}
	var out strings.Builder
	printFar(&out, localapi.Entries{Entries: []localapi.Entry{e}}, true)
	printQuestionsThere(&out, waitsThere{Mail: &localapi.RemoteMail{Questions: []localapi.Entry{e}}})
	if strings.Count(out.String(), "bot@bbbbbbbb") != 2 || strings.Contains(out.String(), node.MarkThisMachine) {
		t.Fatal(out.String())
	}
}
