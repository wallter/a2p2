package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Through run, against a whole daemon: one that starts with the "wake" of
// v0.21.1, wakes a session that asks for no permission, and reads "off" at the
// next wake without a restart. doctor lists a question through run too.
func TestMailWakesASessionThatAsksForNoPermissionUnlessWakeIsOff(t *testing.T) {
	d := wholeDaemonListening(t, "127.0.0.1:1", func(string) (net.Listener, error) {
		return net.Listen("tcp", "127.0.0.1:0")
	}, `"wake":"always",`)
	t.Setenv("A2P2_HOME", d.home)
	t.Setenv("HOME", t.TempDir())
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CLAUDE_PROJECT_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "HERMES_HOME", "PI_CODING_AGENT_DIR", "A2P2_NAME"} {
		t.Setenv(v, "")
	}
	log := codexStub(t)
	a2p2 := func(args ...string) string {
		t.Helper()
		out, err := cli(t, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	hook := func() {
		t.Helper()
		in := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(in, []byte(`{"session_id":"s-1","cwd":"/work/reader","permission_mode":"bypassPermissions"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(in)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		old := os.Stdin
		os.Stdin = f
		defer func() { os.Stdin = old }()
		a2p2("hook", "--harness", "codex", "--event", "Wake", "--as", "reader")
	}
	a2p2("send", "--as", "reader", "here")
	a2p2("send", "--as", "writer", "--to", "reader", "news")
	hook()
	if n := strings.Count(log(), "--thread=s-1"); n != 1 {
		t.Fatalf("woken %d times: %q", n, log())
	}
	if err := os.WriteFile(filepath.Join(d.home, "config.json"), []byte(`{"wake":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a2p2("send", "--as", "writer", "--to", "reader", "more")
	hook()
	if n := strings.Count(log(), "--thread=s-1"); n != 1 {
		t.Fatalf("woken %d times with wake off: %q", n, log())
	}

	a2p2("send", "--as", "writer", "--to", "human", "--choice", "yes", "Ship it?")
	out, _ := cli(t, "doctor")
	for _, want := range []string{"waiting: question", "writer@", "asks: Ship it?", "answer with a2p2 reply "} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}
}

// codexStub is a program codex on PATH that logs its arguments.
func codexStub(t *testing.T) (log func() string) {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, "log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + path + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func() string { b, _ := os.ReadFile(path); return string(b) }
}
