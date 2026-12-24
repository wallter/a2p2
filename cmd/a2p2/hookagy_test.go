package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	h := d.wakeHookOf(t, "agy", reader, harness.WakeCall{Session: "c-1", Mode: "default"})
	const sent = "token\nagentapi\nsend-message\nc-1\n" + harness.WakePrompt + "\n"
	d.listening(t, "reader")
	d.mail(t, writer, reader)
	until(t, func() bool { return log() == sent }, log)
	_ = filepath.WalkDir(h.home, func(p string, e os.DirEntry, _ error) error {
		if b, _ := os.ReadFile(p); strings.Contains(string(b), agyToken) {
			t.Errorf("%s holds the token", p)
		}
		return nil
	})
	// The person stops the agent: mail that comes next starts nothing.
	d.listening(t, "reader")
	c := newCmd(t.Context(), "hook")
	c.home = h.home
	c.agyHook(harness.StoppedEvent, "", []byte(`{"conversationId":"c-1","terminationReason":"USER_CANCELED"}`))
	d.mail(t, writer, reader)
	quiet(t, h.done)
	if log() != sent {
		t.Errorf("woken after a stop: %s", log())
	}
}

func TestTheAgyWaiterEndsAfterAFewFailedSendsAndDoesNotTryThatMailAgain(t *testing.T) {
	_, log := agySession(t, "1")
	d := newDaemonForCLI(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	call := harness.WakeCall{Session: "c-1", Mode: "default"}
	h := d.wakeHookOf(t, "agy", reader, call)
	select {
	case err := <-h.done:
		if err == nil || strings.Contains(err.Error(), agyToken) || strings.Count(log(), "send-message") != wakeTries {
			t.Errorf("%v: %s", err, log())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the waiter goes on")
	}
	if _, err := os.Stat(agyMarker(h.home, "c-1")); err == nil {
		t.Error("the waiter left its marker, so no later hook starts another")
	}
	d.wakeHookOf(t, "agy", reader, call)
	d.listening(t, "reader") // and stays so: that mail is given up
	time.Sleep(100 * time.Millisecond)
	d.listening(t, "reader")
	if strings.Count(log(), "send-message") != wakeTries {
		t.Errorf("tried again: %s", log())
	}
	d.mail(t, writer, reader)
	until(t, func() bool { return strings.Count(log(), "send-message") > wakeTries }, log)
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

func TestAnOldAgyWaiterDoesNotRemoveTheMarkerThatANewOneIsWriting(t *testing.T) {
	server, _ := agySession(t, "0")
	home := t.TempDir()
	marker := agyMarker(home, "c-1")
	release, ok := agyWaits(t.Context(), func() {}, home, "c-1", server.Addr().String(), time.Minute)
	if !ok {
		t.Fatal("not started")
	}
	released := make(chan struct{})
	if err := agyMark(home, func() { // the new one, stopped before it writes
		go func() { release(); close(released) }()
		time.Sleep(50 * time.Millisecond)
		if !agyCurrent(home, "c-1") {
			t.Error("the old waiter did not wait for the new one")
		}
		if err := os.WriteFile(marker, []byte("1"), 0o600); err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	<-released
	if b, _ := os.ReadFile(marker); string(b) != "1" {
		t.Errorf("the marker is %q", b)
	}
}

func TestTheAgyWaiterGetsAnInputLargerThanAPipeHolds(t *testing.T) {
	dir := t.TempDir()
	program, got := filepath.Join(dir, "a2p2"), filepath.Join(dir, "got")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nwc -c > '"+got+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- startAgyWaiter(program, make([]byte, 300_000)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hook hangs")
	}
	read := func() string { b, _ := os.ReadFile(got); return strings.TrimSpace(string(b)) }
	until(t, func() bool { return read() == "300000" }, read)
}
