package harness

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
)

type wakeRun struct {
	err    error
	stderr string
}

// wakePace is quick; the home of the hook has no config.json.
var wakePace = mailwait.Pace{Retry: 5 * time.Millisecond, RetryCap: 20 * time.Millisecond, Settle: time.Millisecond}

func (d *hookDaemon) startWake(ctx context.Context, agent string) chan wakeRun {
	var errOut bytes.Buffer
	r := HookRun{Harness: "claude", Home: d.home, Stderr: &errOut, Pace: wakePace, Start: startedElsewhere}
	done := make(chan wakeRun, 1)
	go func() {
		err := r.hookWake(ctx, d.cl, agent, "", nil)
		done <- wakeRun{err, errOut.String()}
	}()
	return done
}

func (d *hookDaemon) wakeAgent(t *testing.T, label string) string {
	t.Helper()
	a, err := d.s.Register(t.Context(), "claude", label, "/work/"+label)
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func (d *hookDaemon) listening(t *testing.T, label string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !d.s.Listening(label); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the hook never waited")
		}
	}
}

func (d *hookDaemon) mail(t *testing.T, from, to string) {
	t.Helper()
	if err := d.cl.Call(t.Context(), "send", localapi.SendReq{Agent: from, Text: "zq7 private words", To: []string{to}}, nil); err != nil {
		t.Fatal(err)
	}
}

func hookEnds(t *testing.T, done chan wakeRun, wakes bool, why string) {
	t.Helper()
	select {
	case r := <-done:
		if wakes && (r.err != ErrWake || r.stderr != WakePrompt+"\n") || !wakes && (r.err != nil || r.stderr != "") {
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
	d := newHookDaemon(t)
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
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	done := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	hookEnds(t, d.startWake(t.Context(), reader), false, "a second Stop")
	hookStays(t, done, "the first hook after a second Stop")
	own := make(chan error, 1)
	go func() {
		q := localapi.MailReq{InboxReq: localapi.InboxReq{Agent: reader, WaitMS: 60000}}
		own <- d.cl.Call(t.Context(), "wait", q, nil)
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
	d := newHookDaemonWith(t, func(h http.Handler) http.Handler {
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
	d := newHookDaemonWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/wait") {
				r.URL.Path += "_unknown"
			}
			h.ServeHTTP(w, r)
		})
	})
	hookEnds(t, d.startWake(t.Context(), d.wakeAgent(t, "reader")), false, "an older daemon")
}

func (d *hookDaemon) replaceWith(t *testing.T, wrap func(http.Handler) http.Handler) {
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
	d := newHookDaemon(t)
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
	d := newHookDaemon(t)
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
		if r.err != ErrWake || r.stderr != WakePrompt+"\n" {
			t.Fatalf("%v %q", r.err, r.stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hook still waits")
	}
	hookEnds(t, d.startWake(t.Context(), reader), false, "the next hook, still refused, must not loop")
}

func TestClaudeWakeWithClosedOutputLeavesMailForNextHook(t *testing.T) {
	t.Parallel()
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	in, out := io.Pipe()
	in.Close()
	defer out.Close()
	r := HookRun{Harness: "claude", Home: d.home, Stderr: out, Pace: wakePace, Start: startedElsewhere}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := r.hookWake(ctx, d.cl, reader, "", nil); err != io.ErrClosedPipe {
		t.Fatalf("closed output: %v", err)
	}
	hookEnds(t, d.startWake(ctx, reader), true, "retry after closed output")
}
