package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
)

const agyToken = "token-that-must-stay-in-the-environment"

// agySession is a stand-in agy: its address, and a program agy on PATH that
// logs its arguments and whether it got the token, and exits with code.
func agySession(t *testing.T, code string) (server net.Listener, log func() string) {
	t.Helper()
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	bin := t.TempDir()
	path := filepath.Join(bin, "log")
	script := "#!/bin/sh\n[ \"$ANTIGRAVITY_CSRF_TOKEN\" = " + agyToken + " ] && echo token >> '" + path + "'\nprintf '%s\\n' \"$@\" >> '" + path + "'\nexit " + code + "\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("ANTIGRAVITY_LS_ADDRESS", server.Addr().String())
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", agyToken)
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "c-1")
	t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", "c-1")
	return server, func() string { b, _ := os.ReadFile(path); return string(b) }
}

func until(t *testing.T, ok func() bool, state func() string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", state())
		}
	}
}

func TestAgyIsWokenWithTheFixedPromptAndTheTokenOnlyInTheEnvironment(t *testing.T) {
	_, log := agySession(t, "0")
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	_, home, done := d.wakeHookOf(t, "agy", reader, harness.WakeCall{Session: "c-1", Mode: "default"})
	const sent = "token\nagentapi\nsend-message\nc-1\n" + harness.WakePrompt + "\n"
	d.listening(t, "reader")
	d.mail(t, writer, reader)
	until(t, func() bool { return log() == sent }, log)
	_ = filepath.WalkDir(home, func(p string, e os.DirEntry, _ error) error {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), agyToken) {
			t.Errorf("%s holds the token", p)
		}
		return nil
	})
	// The person stops the agent: mail that comes next starts nothing.
	d.listening(t, "reader")
	c := newCmd(t.Context(), "hook")
	c.home = home
	c.agyHook(harness.StoppedEvent, "", []byte(`{"conversationId":"c-1","terminationReason":"USER_CANCELED"}`))
	d.mail(t, writer, reader)
	quiet(t, done)
	if log() != sent {
		t.Errorf("woken after a stop: %s", log())
	}
}

func TestTheAgyWaiterEndsAfterAFailedSendAndDoesNotTryAgain(t *testing.T) {
	_, log := agySession(t, "1")
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	_, home, done := d.wakeHookOf(t, "agy", reader, harness.WakeCall{Session: "c-1", Mode: "default"})
	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), agyToken) || strings.Count(log(), "send-message") != 1 {
			t.Errorf("%v: %s", err, log())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiter goes on")
	}
	if _, err := os.Stat(agyMarker(home, "c-1")); err == nil {
		t.Error("the waiter left its marker, so no later hook starts another")
	}
}

func TestAnAgyWaiterEndsWithAgyOrWhenANewerOneTakesOver(t *testing.T) {
	const every = 5 * time.Millisecond
	server, _ := agySession(t, "0")
	home := t.TempDir()
	waits := func() (ended chan struct{}, release func()) {
		t.Helper()
		ended = make(chan struct{})
		release, ok := agyWaits(t.Context(), func() { close(ended) }, home, "c-1", server.Addr().String(), every)
		if !ok {
			t.Fatal("not started")
		}
		return ended, release
	}
	over := func(ended chan struct{}) {
		t.Helper()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("still waits")
		}
	}
	first, release := waits()
	if err := os.WriteFile(agyMarker(home, "c-1"), []byte("1"), 0o600); err != nil { // another process
		t.Fatal(err)
	}
	over(first)
	release()
	if b, _ := os.ReadFile(agyMarker(home, "c-1")); string(b) != "1" {
		t.Error("the old waiter removed the marker of the new one")
	}
	second, _ := waits()
	server.Close()
	over(second)
}

func TestOnlyTheRootConversationOfAgyIsWoken(t *testing.T) {
	env := map[string]string{"ANTIGRAVITY_LS_ADDRESS": "127.0.0.1:1", "ANTIGRAVITY_CSRF_TOKEN": "x", "ANTIGRAVITY_CONVERSATION_ID": "c-1", "ANTIGRAVITY_ROOT_CONVERSATION_ID": "c-1"}
	for _, x := range []struct {
		key, val, conversation string
		want                   bool
	}{
		{"", "", "c-1", true},
		{"ANTIGRAVITY_ROOT_CONVERSATION_ID", "c-0", "c-1", false}, // a sub-agent
		{"", "", "c-2", false},
		{"", "", "../c-1", false},
		{"ANTIGRAVITY_CSRF_TOKEN", "", "c-1", false},
		{"ANTIGRAVITY_LS_ADDRESS", "", "c-1", false},
	} {
		get := func(k string) string {
			if k == x.key {
				return x.val
			}
			return env[k]
		}
		if got := agyRoot(get, x.conversation); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}

func TestAgyWithoutPermissionPromptsIsKnownByItsFlag(t *testing.T) {
	tree := map[int]struct {
		parent int
		args   string
	}{9: {8, "sh -c a2p2 hook"}, 8: {7, "agy --dangerously-skip-permissions"}, 7: {1, "bash"}, 5: {4, "sh -c a2p2 hook"}, 4: {1, "agy"}}
	line := func(pid int) (int, string) { return tree[pid].parent, tree[pid].args }
	if agyMode(9, line) != "bypassPermissions" || agyMode(5, line) != "default" {
		t.Error(agyMode(9, line), agyMode(5, line))
	}
	if parent, args := processLine(os.Getpid()); parent != os.Getppid() || args == "" {
		t.Errorf("%d %q", parent, args)
	}
	if harness.Wakes("agy", "", "bypassPermissions") || !harness.Wakes("agy", daemon.WakeAlways, "bypassPermissions") {
		t.Error("the setting does not hold for agy")
	}
}
