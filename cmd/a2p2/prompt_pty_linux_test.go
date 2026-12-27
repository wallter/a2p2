package main

// The questions of the command line at a real terminal: Ctrl-C is the key, so
// the terminal itself sends the signal.

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// pty opens a pseudo-terminal; the program gets the second file as its terminal.
func pty(t *testing.T) (main, side *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no pseudo-terminals here:", err)
	}
	t.Cleanup(func() { m.Close() })
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return m, s
}

// noAgent leaves out what says that a shell is an agent's.
func noAgent(env []string) []string {
	return slices.DeleteFunc(env, func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return slices.ContainsFunc(agentShells, func(a struct{ env, harness string }) bool { return a.env == name })
	})
}

func TestCtrlCAndTERMEndAQuestionAtATerminal(t *testing.T) {
	t.Parallel()
	questions := map[string]struct {
		args   []string
		prompt string
	}{
		"a yes":           {[]string{"net", "on"}, "Type yes: "},
		"a pasted invite": {[]string{"join"}, "starting with a2p2: "},
	}
	stops := map[string]struct {
		status int
		send   func(t *testing.T, term *os.File, p *os.Process)
	}{
		"Ctrl-C": {130, func(t *testing.T, term *os.File, _ *os.Process) {
			if _, err := term.Write([]byte{3}); err != nil {
				t.Fatal(err)
			}
		}},
		"TERM": {143, func(t *testing.T, _ *os.File, p *os.Process) {
			if err := p.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for qname, q := range questions {
		for sname, stop := range stops {
			t.Run(qname+" "+sname, func(t *testing.T) {
				t.Parallel()
				term, side := pty(t)
				prog := exec.Command(os.Args[0], q.args...)
				home := t.TempDir()
				if err := os.Chmod(home, 0o700); err != nil {
					t.Fatal(err)
				}
				prog.Env = append(noAgent(os.Environ()), "A2P2_TEST_EXEC_MAIN=1", "A2P2_HOME="+home)
				prog.Stdin, prog.Stdout, prog.Stderr = side, side, side
				prog.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
				if err := prog.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = prog.Process.Kill() })
				said := make(chan string, 64)
				go func() {
					buf := make([]byte, 4096)
					for {
						n, err := term.Read(buf)
						if n > 0 {
							said <- string(buf[:n])
						}
						if err != nil {
							return
						}
					}
				}()
				var all strings.Builder
				expect := func(want string) {
					for !strings.Contains(all.String(), want) {
						select {
						case s := <-said:
							all.WriteString(s)
						case <-time.After(60 * time.Second):
							t.Fatalf("no %q in %q", want, all.String())
						}
					}
				}
				expect(q.prompt)
				stop.send(t, term, prog.Process)
				ended := make(chan error, 1)
				go func() { ended <- prog.Wait() }()
				select {
				case err := <-ended:
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != stop.status {
						t.Fatalf("%v: %q", err, all.String())
					}
				case <-time.After(60 * time.Second):
					t.Fatalf("the question did not end: %q", all.String())
				}
				expect("nothing changed")
			})
		}
	}
}
