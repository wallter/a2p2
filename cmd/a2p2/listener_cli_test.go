package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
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
	hook := make(chan error, 1)
	go func() {
		q := localapi.MailReq{Hook: true, InboxReq: localapi.InboxReq{Agent: reader, WaitMS: 60000, Listen: &localapi.ListenReq{Kind: node.ListenHook, Since: time.Now()}}}
		hook <- d.cl.Call(t.Context(), "wait", q, nil)
	}()
	d.listening(t, "reader")
	see("the wake hook", "open, wake hook since ", node.Listener{State: node.ListenerOpen, Kind: node.ListenHook})
	if out, _, _ := d.run(t, false, "", "status", "--agent", "reader"); !strings.Contains(out, "addressed mail wakes it") {
		t.Fatal(out)
	}
	d.mail(t, writer, reader)
	if err := <-hook; err != nil {
		t.Fatal(err)
	}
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

func TestTheWakeHookOfClaudeCodeExitsWithTwoWhenThereIsMail(t *testing.T) {
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.s.MarkActive(reader)
	d.mail(t, writer, reader)
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv("A2P2_HOME", filepath.Dir(d.sock))
	hookInputOf(t, map[string]string{"cwd": "/work/reader", "permission_mode": "default"})
	out, err := cli(t, "hook", "--harness", "claude", "--event", "Wake")
	if exitStatus(err) != 2 || out != "" {
		t.Fatalf("exit %d (%v), printed %q", exitStatus(err), err, out)
	}
}
