package main

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
)

type wakeRun struct {
	err    error
	stderr string
}

func (d *daemonForCLI) startWake(ctx context.Context, agent string) chan wakeRun {
	c := newCmd(ctx, "hook")
	var errOut bytes.Buffer
	c.errOut = &errOut
	c.pace = waitPace{retry: 5 * time.Millisecond, retryCap: 20 * time.Millisecond}
	done := make(chan wakeRun, 1)
	go func() {
		err := c.hookWake(d.cl, "claude", agent, harness.WakeCall{})
		done <- wakeRun{err, errOut.String()}
	}()
	return done
}

func (d *daemonForCLI) wakeAgent(t *testing.T, label string) string {
	t.Helper()
	a, err := d.s.Register(t.Context(), "claude", label, "/work/"+label)
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func (d *daemonForCLI) listening(t *testing.T, label string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !d.s.Listening(label); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the hook never waited")
		}
	}
}

func (d *daemonForCLI) mail(t *testing.T, from, to string) {
	t.Helper()
	if err := d.cl.Call(t.Context(), "send", localapi.SendReq{Agent: from, Text: "zq7 private words", To: []string{to}}, nil); err != nil {
		t.Fatal(err)
	}
}

func hookEnds(t *testing.T, done chan wakeRun, wakes bool, why string) {
	t.Helper()
	select {
	case r := <-done:
		if wakes && (exitStatus(r.err) != exitWake || r.stderr != harness.WakePrompt+"\n") || !wakes && (r.err != nil || r.stderr != "") {
			t.Fatalf("%s: %v %q", why, r.err, r.stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: the hook still waits", why)
	}
}

func hookStays(t *testing.T, done chan wakeRun, why string) {
	t.Helper()
	select {
	case r := <-done:
		t.Fatalf("%s: the hook ended: %v %q", why, r.err, r.stderr)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestTheWakeHookWakesOnceWithTheFixedPromptForMailLeftUnread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	done := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	d.mail(t, writer, reader)
	hookEnds(t, done, true, "new mail")
	ctx, cancel := context.WithCancel(t.Context())
	done = d.startWake(ctx, reader)
	d.listening(t, "reader")
	hookStays(t, done, "the same mail, still unread")
	d.mail(t, writer, reader)
	hookEnds(t, done, true, "newer mail")
	done = d.startWake(ctx, reader)
	d.listening(t, "reader")
	cancel()
	hookEnds(t, done, false, "the session ended")
}

func TestTheWakeHookEndsQuietlyWhenAnotherWaitOpens(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	done := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	hookEnds(t, d.startWake(t.Context(), reader), false, "a second Stop")
	hookStays(t, done, "the first hook after a second Stop")
	own := make(chan error, 1)
	go func() {
		q := localapi.InboxReq{Agent: reader, WaitMark: true, WaitMS: 60000}
		own <- d.cl.Call(t.Context(), q.Route(), q, nil)
	}()
	hookEnds(t, done, false, "the agent's own wait")
	d.mail(t, writer, reader)
	if err := <-own; err != nil {
		t.Fatal(err)
	}
}

func TestTheWakeHookRidesOutADaemonThatIsAwayWithoutSpinningAndStillWakes(t *testing.T) {
	t.Parallel()
	var away atomic.Bool
	var refused atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if away.Load() && strings.HasSuffix(r.URL.Path, "/wait") {
				refused.Add(1)
				localapi.StartingOrStopping(w)
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	away.Store(true)
	done := d.startWake(t.Context(), reader)
	hookStays(t, done, "the daemon is away")
	if n := refused.Load(); n < 2 || n > 40 {
		t.Fatalf("%d calls in 150 ms with pauses of 5 to 20 ms", n)
	}
	d.mail(t, writer, reader)
	away.Store(false)
	hookEnds(t, done, true, "the daemon is back with mail")
}

func TestAWakeHookWhoseParentIsGoneEnds(t *testing.T) {
	t.Parallel()
	var parent atomic.Int64
	parent.Store(41)
	ctx, end := context.WithCancel(t.Context())
	defer end()
	go whileParentLives(ctx, end, func() int { return int(parent.Load()) }, time.Millisecond)
	select {
	case <-ctx.Done():
		t.Fatal("ended while the parent lives")
	case <-time.After(20 * time.Millisecond):
	}
	parent.Store(1)
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the hook outlived its parent")
	}
}

func TestTheWakeHookEndsQuietlyAtADaemonThatKnowsNoWakeWait(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/wait") {
				r.URL.Path += "_unknown"
			}
			h.ServeHTTP(w, r)
		})
	})
	hookEnds(t, d.startWake(t.Context(), d.wakeAgent(t, "reader")), false, "an older daemon")
}

func TestAWakeHookEndedBeforeItsReportLeavesTheMailForTheNextOne(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	c := newCmd(ctx, "hook")
	if c.waitToWake(ctx, endsAfterAnswer{d.cl, cancel}, reader) == nil {
		t.Fatal("a hook whose session is gone woke it")
	}
	hookEnds(t, d.startWake(t.Context(), reader), true, "the next hook")
}

// endsAfterAnswer ends the hook when the daemon has answered its wait.
type endsAfterAnswer struct {
	rawClient
	end func()
}

func (e endsAfterAnswer) CallRaw(ctx context.Context, op string, in, out any) ([]byte, error) {
	raw, err := e.rawClient.CallRaw(ctx, op, in, out)
	if op == "wait" {
		e.end()
	}
	return raw, err
}

func (d *daemonForCLI) replaceWith(t *testing.T, wrap func(http.Handler) http.Handler) {
	t.Helper()
	d.stopLocalAPI(t)
	// A daemon that is replaced takes its waits with it. This one keeps its
	// surface, so the old wait has to end before the hook asks again.
	for end := time.Now().Add(10 * time.Second); d.s.Listening("reader"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the old wait never ended")
		}
	}
	d.h = wrap(localapi.Handler(d.s, localapi.Info{Version: "t-next"}))
	d.startLocalAPI(t)
}

func TestTheWakeHookKeepsWaitingAcrossAnUpgradeThatStillKnowsItsCall(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	done := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	d.replaceWith(t, func(h http.Handler) http.Handler { return h })
	d.listening(t, "reader")
	d.mail(t, writer, reader)
	hookEnds(t, done, true, "mail after the upgrade")
}

func TestTheWakeHookStartsATurnWhenAnUpgradeRefusesItsWait(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader := d.wakeAgent(t, "reader")
	done := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	d.replaceWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/wait") {
				r.URL.Path += "_unknown"
			}
			h.ServeHTTP(w, r)
		})
	})
	select {
	case r := <-done:
		if exitStatus(r.err) != exitWake || r.stderr != harness.WakePrompt+"\n" {
			t.Fatalf("%v %q", r.err, r.stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hook still waits")
	}
	hookEnds(t, d.startWake(t.Context(), reader), false, "the next hook, still refused, must not loop")
}
