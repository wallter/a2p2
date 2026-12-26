package main

// Ctrl-C and TERM end every read of the command line at once.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// openPipe is standard input that never ends and never brings anything.
func openPipe(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); r.Close() })
	return r
}

// stopSoon is a context that a signal cancels while the command reads.
func stopSoon(t *testing.T, sig os.Signal) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	timer := time.AfterFunc(20*time.Millisecond, func() { cancel(signalled{sig}) })
	t.Cleanup(func() { timer.Stop(); cancel(nil) })
	return ctx
}

func within(t *testing.T, what string, run func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not end", what)
		return nil
	}
}

func TestEveryReadOfStandardInputEndsWithTheSignal(t *testing.T) {
	t.Parallel()
	reads := map[string]struct {
		term bool
		run  func(c *cmd) error
		said string
	}{
		"send":               {false, func(c *cmd) error { return send(c, []string{"--as", "bot"}) }, "nothing was sent"},
		"send -":             {true, func(c *cmd) error { return send(c, []string{"--as", "bot", "-"}) }, "nothing was sent"},
		"reply":              {false, func(c *cmd) error { return replyCmd(c, []string{"--as", "bot", "0123456789ab"}) }, "nothing was sent"},
		"net check --invite": {false, func(c *cmd) error { return netCmd(c, []string{"check", "--invite"}) }, "nothing changed"},
		"a yes":              {true, func(c *cmd) error { c.askYes("Type yes: "); return c.halted }, "nothing changed"},
		"a paste":            {true, func(c *cmd) error { c.ask("Paste: "); return c.halted }, "nothing changed"},
	}
	for name, read := range reads {
		for sig, status := range map[os.Signal]int{os.Interrupt: 130, syscall.SIGTERM: 143} {
			t.Run(name+" "+sig.String(), func(t *testing.T) {
				t.Parallel()
				c := newCmd(stopSoon(t, sig), "send")
				c.rawIn = openPipe(t)
				c.term = func() bool { return read.term }
				c.out, c.errOut = io.Discard, io.Discard
				c.fs.SetOutput(io.Discard)
				err := within(t, name, func() error { return read.run(c) })
				if exitStatus(err) != status || err == nil || !strings.Contains(err.Error(), read.said) {
					t.Fatalf("exit %d, %v", exitStatus(err), err)
				}
			})
		}
	}
}

// A second read after a stop must not start another one.
func TestAfterAStopNothingMoreIsAsked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(signalled{os.Interrupt})
	c := newCmd(ctx, "confirm")
	c.rawIn = openPipe(t)
	var said strings.Builder
	c.errOut = &said
	if within(t, "ask", func() error {
		if c.askYes("Type yes: ") || c.ask("again: ") != "" {
			return errors.New("answered")
		}
		return nil
	}) != nil || said.Len() != 0 {
		t.Fatalf("asked after the stop: %q", said.String())
	}
}

// The program itself, as a shell starts it, with a pipe that stays open.
func TestASignalEndsTheRealProgramThatWaitsForItsText(t *testing.T) {
	t.Parallel()
	for sig, status := range map[syscall.Signal]int{syscall.SIGINT: 130, syscall.SIGTERM: 143} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			prog := exec.Command(os.Args[0], "send", "--as", "bot")
			home := t.TempDir()
			if err := os.Chmod(home, 0o700); err != nil {
				t.Fatal(err)
			}
			prog.Env = append(os.Environ(), "A2P2_TEST_EXEC_MAIN=1", "A2P2_TEST_STDIN_NOTICE=1ms", "A2P2_HOME="+home)
			prog.Stdin = openPipe(t)
			errOut, err := prog.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := prog.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = prog.Process.Kill() })
			lines := bufio.NewReader(errOut)
			if line, err := lines.ReadString('\n'); !strings.Contains(line, "reading the text") {
				t.Fatalf("it does not say that it reads: %q %v", line, err)
			}
			if err := prog.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			rest := make(chan string, 1)
			go func() { b, _ := io.ReadAll(lines); rest <- string(b) }()
			var said string
			select {
			case said = <-rest:
			case <-time.After(10 * time.Second):
				t.Fatal("the program did not end")
			}
			var exit *exec.ExitError
			if err := prog.Wait(); !errors.As(err, &exit) || exit.ExitCode() != status || !strings.Contains(said, "nothing was sent") {
				t.Fatalf("%v: %q", err, said)
			}
		})
	}
}
