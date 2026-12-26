package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
	"github.com/wallter/a2p2/internal/node"
)

func TestStatusSaysWhatListensForAnAgentInTheSameWords(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	see := func(why, want string, l node.Listener) {
		t.Helper()
		for _, args := range [][]string{{"--agent", "reader"}, {"--agent", "reader", "--listening"}, nil} {
			out, _, err := d.run(t, false, "", "status", args...)
			if err != nil || !strings.Contains(out, want) || strings.Contains(out, "scope unknown") || strings.Contains(out, "another session") {
				t.Fatalf("%s, status %v: %q %v", why, args, out, err)
			}
			raw, _, err := d.run(t, true, "", "status", append(args, "--json")...)
			var got struct {
				Agent     string
				Listener  node.Listener
				Listeners map[string]node.Listener
			}
			if err != nil || json.Unmarshal([]byte(raw), &got) != nil {
				t.Fatal(raw, err)
			}
			if args == nil {
				got.Listener = got.Listeners[reader]
			}
			if args == nil && l.State == node.ListenerUnknown {
				l.State = ""
			}
			if got.Listener.State != l.State || got.Listener.Kind != l.Kind || got.Listener.Why != l.Why {
				t.Fatalf("%s, status %v: %+v", why, args, got)
			}
		}
	}
	see("before any", " since the daemon started ", node.Listener{State: node.ListenerUnknown})
	hook := d.startWake(t.Context(), reader)
	d.listening(t, "reader")
	see("the wake hook", "open, wake hook since ", node.Listener{State: node.ListenerOpen, Kind: node.ListenHook})
	if out, _, _ := d.run(t, false, "", "status", "--agent", "reader"); !strings.Contains(out, "addressed mail wakes it") {
		t.Fatal(out)
	}
	d.mail(t, writer, reader)
	hookEnds(t, hook, true, "mail")
	see("the hook woke", "none open, wake hook ended ", node.Listener{State: node.ListenerEnded, Kind: node.ListenHook, Why: node.EndedMail})
	if _, _, err := d.run(t, false, "", "inbox", "--as", "reader"); err != nil {
		t.Fatal(err)
	}
	wait := d.runBackground(t, "wait", "--as", "reader", "--settle", "0")
	d.untilListening(t, "reader")
	see("a wait", "open, a2p2 wait since ", node.Listener{State: node.ListenerOpen, Kind: node.ListenWait})
	d.mail(t, writer, reader)
	wait.finished(t)
	see("the wait ended", "none open, a2p2 wait ended ", node.Listener{State: node.ListenerEnded, Kind: node.ListenWait, Why: node.EndedMail})
	if _, _, err := d.run(t, false, "", "wait", "--as", "reader", "--wait", "1"); !errors.Is(err, mailwait.ErrRanOut) {
		t.Fatal(err)
	}
	see("the wait timed out", "(time was up)", node.Listener{State: node.ListenerEnded, Kind: node.ListenWait, Why: node.EndedTimeUp})
}

func TestAWakeHookThatBeginsWhileTheDaemonIsReplacedWaitsForIt(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_NAME", "")
	d := newDaemonForCLI(t)
	d.stopLocalAPI(t)
	run := func(gone time.Duration) chan string {
		c := newCmd(t.Context(), "hook")
		c.pace = mailwait.Pace{Retry: 5 * time.Millisecond, Gone: gone}
		c.rawIn = strings.NewReader(`{"cwd":"/work/reader","permission_mode":"default"}`)
		out := make(chan string, 1)
		go func() { agent, _ := c.hookAgent(d.cl, "claude", "", c.hookInput()); out <- agent }()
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
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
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
		c := newCmd(t.Context(), "hook")
		c.pace = pace
		c.rawIn = strings.NewReader(`{"cwd":"/work/reader","permission_mode":"default"}`)
		began := time.Now()
		agent, _ := c.hookAgent(d.cl, "claude", "", c.hookInput())
		if took := time.Since(began); agent != "" || took < pace.Gone/2 || took > hookCallFor/2 {
			t.Errorf("%d: %q after %v", i, agent, took)
		}
	}
}
