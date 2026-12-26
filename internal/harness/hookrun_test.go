package harness

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// hookDaemon is a daemon as a hook finds it: its local API can stop, and come
// back as another version.
type hookDaemon struct {
	s    *node.Surface
	cl   *localapi.Client
	home string
	h    http.Handler
	srv  *http.Server
}

func newHookDaemon(t *testing.T) *hookDaemon {
	t.Helper()
	return newHookDaemonWith(t, func(h http.Handler) http.Handler { return h })
}

func newHookDaemonWith(t *testing.T, wrap func(http.Handler) http.Handler) *hookDaemon {
	t.Helper()
	home := surfacetest.TempDir(t, "a2p2")
	d := &hookDaemon{s: surfacetest.NewMachine(t).S, cl: daemon.Client(home), home: home}
	d.h = wrap(localapi.Handler(d.s, localapi.Info{Version: "t"}))
	d.startLocalAPI(t)
	return d
}

// startedElsewhere is for a hook that looks while the test's daemon comes back:
// it can take the new socket for that of a crashed one.
func startedElsewhere(context.Context, string) (*localapi.Client, error) { return nil, nil }

func (d *hookDaemon) startLocalAPI(t *testing.T) {
	t.Helper()
	l, err := net.Listen("unix", daemon.SockPath(d.home))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: d.h}
	d.srv = srv
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

func (d *hookDaemon) stopLocalAPI(t *testing.T) {
	t.Helper()
	d.srv.Close()
	os.Remove(daemon.SockPath(d.home))
}

func TestAWakeHookThatBeginsWhileTheDaemonIsReplacedWaitsForIt(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_NAME", "")
	d := newHookDaemon(t)
	d.stopLocalAPI(t)
	run := func(gone time.Duration) chan string {
		r := HookRun{Harness: "claude", Pace: mailwait.Pace{Retry: 5 * time.Millisecond, Gone: gone},
			Stdin: strings.NewReader(`{"cwd":"/work/reader","permission_mode":"default"}`)}
		out := make(chan string, 1)
		go func() { agent, _ := r.hookAgent(t.Context(), d.cl, "", r.hookInput()); out <- agent }()
		return out
	}
	get := func(out chan string) string {
		t.Helper()
		select {
		case agent := <-out:
			return agent
		case <-time.After(10 * time.Second):
			t.Fatal("still asking")
			return ""
		}
	}
	if got := get(run(20 * time.Millisecond)); got != "" {
		t.Fatalf("no daemon came: %q", got)
	}
	out := run(10 * time.Second)
	time.Sleep(30 * time.Millisecond)
	reader := d.wakeAgent(t, "reader")
	d.s.MarkActive(reader)
	d.startLocalAPI(t)
	if got := get(out); got != reader {
		t.Fatalf("the daemon is back: %q", got)
	}
}

func TestAWakeHookGivesUpInTimeOnADaemonThatTakesTheCallAndDoesNotAnswer(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_NAME", "")
	d := newHookDaemonWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != localapi.Prefix+"unread" {
				h.ServeHTTP(w, r)
				return
			}
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		})
	})
	for i, pace := range []mailwait.Pace{
		{Retry: time.Millisecond, Gone: 300 * time.Millisecond}, // the deadline ends a call
		{Retry: hookCallFor, Gone: 300 * time.Millisecond},      // or a pause
	} {
		if i == 1 {
			d.stopLocalAPI(t)
		}
		r := HookRun{Harness: "claude", Pace: pace, Stdin: strings.NewReader(`{"cwd":"/work/reader","permission_mode":"default"}`)}
		began := time.Now()
		agent, _ := r.hookAgent(t.Context(), d.cl, "", r.hookInput())
		if took := time.Since(began); agent != "" || took < pace.Gone/2 || took > hookCallFor/2 {
			t.Errorf("%d: %q after %v", i, agent, took)
		}
	}
}
