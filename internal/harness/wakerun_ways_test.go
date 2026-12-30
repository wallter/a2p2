package harness

import (
	"bufio"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

// runningHook is a running hook of a harness: the lines it prints, and the pipe on
// which a plugin answers.
type runningHook struct {
	lines   *bufio.Scanner
	answers *io.PipeWriter
	home    string
	done    chan error
}

func (d *hookDaemon) wakeHookOf(t *testing.T, name, agent, session string) runningHook {
	t.Helper()
	r, w := io.Pipe()
	in, answers := io.Pipe()
	run := HookRun{Harness: name, Home: t.TempDir(), Stdin: in, Stdout: w, Stderr: io.Discard, Pace: wakePace, Start: startedElsewhere}
	h := runningHook{bufio.NewScanner(r), answers, run.Home, make(chan error, 1)}
	go func() {
		h.done <- run.hookWake(t.Context(), d.cl, agent, session, run.hookInput())
		w.Close()
		in.Close()
	}()
	return h
}

func (h runningHook) wake(t *testing.T) {
	t.Helper()
	line := make(chan string, 1)
	go func() { h.lines.Scan(); line <- h.lines.Text() }()
	select {
	case got := <-line:
		if got != WakePrompt {
			t.Fatalf("line %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no wake")
	}
}

func (h runningHook) answer(t *testing.T, took string) {
	t.Helper()
	if _, err := io.WriteString(h.answers, took+"\n"); err != nil {
		t.Fatal(err)
	}
}

func quiet(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hook still waits")
	}
}

func TestThePluginsHookStaysAndPrintsOneFixedLineAWakeUntilTheSettingTurnsItOff(t *testing.T) {
	t.Parallel()
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	h := d.wakeHookOf(t, "hermes", reader, "")
	for range 2 {
		d.listening(t, "reader")
		d.mail(t, writer, reader)
		h.wake(t)
		h.answer(t, "true")
	}
	d.listening(t, "reader")
	if err := os.WriteFile(filepath.Join(h.home, "config.json"), []byte(`{"wake":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.mail(t, writer, reader)
	if h.lines.Scan() {
		t.Fatalf("turned off: %q", h.lines.Text())
	}
	quiet(t, h.done)
}

// A plugin ends the wait by closing the pipe. What it did not answer wakes the
// next hook; what it took does not.
func TestAWakeThatThePluginDidNotAnswerComesAgainInTheNextHook(t *testing.T) {
	t.Parallel()
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	h := d.wakeHookOf(t, "hermes", reader, "")
	h.wake(t)
	h.answers.Close()
	quiet(t, h.done)

	h = d.wakeHookOf(t, "hermes", reader, "")
	h.wake(t)
	h.answer(t, "true")
	h.answers.Close() // the turn starts at once
	quiet(t, h.done)

	h = d.wakeHookOf(t, "hermes", reader, "")
	d.listening(t, "reader")
	h.answers.Close()
	if h.lines.Scan() {
		t.Error("woken twice for one mail")
	}
	quiet(t, h.done)
}

func TestAWakeThatIsRefusedIsTriedAFewTimesThenOnlyNewerMailWakes(t *testing.T) {
	var logs lockedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	h := d.wakeHookOf(t, "hermes", reader, "")
	d.mail(t, writer, reader)
	for range wakeTries {
		h.wake(t)
		h.answer(t, "false")
	}
	said := func() bool { return strings.Contains(logs.String(), "mail woke no session") }
	until(t, said, logs.String)
	if strings.Contains(logs.String(), "zq7") {
		t.Error("the log holds the message")
	}
	d.mail(t, writer, reader) // the next line is for this one
	h.wake(t)
	h.answer(t, "true")
	h.answers.Close()
	if h.lines.Scan() {
		t.Error("the mail that was given up woke again")
	}
	quiet(t, h.done)
}

// codexStub is a program codex on PATH that logs its arguments and exits as
// the file code says.
func codexStub(t *testing.T) (exits func(code string), log func() string) {
	t.Helper()
	bin := t.TempDir()
	path, code := filepath.Join(bin, "log"), filepath.Join(bin, "code")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + path + "'\nexit $(cat '" + code + "')\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	exits = func(c string) {
		if err := os.WriteFile(code, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exits("0")
	return exits, func() string { b, _ := os.ReadFile(path); return string(b) }
}

func TestTheCodexHookQueuesTheFixedPromptForItsOwnSessionOnceAndEnds(t *testing.T) {
	exits, log := codexStub(t)
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	d.mail(t, writer, reader)
	const sent = "queue\n--thread=s-1\n--message=" + WakePrompt + "\n"
	quiet(t, d.wakeHookOf(t, "codex", reader, "s-1").done)
	if log() != sent {
		t.Fatalf("codex ran with %q", log())
	}
	// Codex fails once: the same mail is tried again, and queued once.
	exits("1")
	d.mail(t, writer, reader)
	h := d.wakeHookOf(t, "codex", reader, "s-1")
	until(t, func() bool { return strings.Count(log(), sent) >= 2 }, log)
	exits("0")
	quiet(t, h.done)
	n := strings.Count(log(), sent)
	h = d.wakeHookOf(t, "codex", reader, "s-1")
	d.listening(t, "reader")
	d.mail(t, writer, reader)
	quiet(t, h.done)
	if strings.Count(log(), sent) != n+1 {
		t.Errorf("queued %d times, then %d", n, strings.Count(log(), sent))
	}
}

func TestCodexKeepsListeningForNewerMailAfterFourFailedQueues(t *testing.T) {
	exits, log := codexStub(t)
	exits("1")
	d := newHookDaemon(t)
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	h := d.wakeHookOf(t, "codex", reader, "s-1")
	d.mail(t, writer, reader)
	const sent = "queue\n--thread=s-1\n--message=" + WakePrompt + "\n"
	until(t, func() bool {
		select {
		case err := <-h.done:
			t.Fatalf("failed queues ended the hook: %v", err)
		default:
		}
		return strings.Count(log(), sent) >= wakeTries && d.s.Listening("reader")
	}, log)

	exits("0")
	d.mail(t, writer, reader)
	quiet(t, h.done)
	if got := log(); got != strings.Repeat(sent, wakeTries+1) {
		t.Fatalf("want four failed attempts and one wake for newer mail, got %q", got)
	}
}

func TestCodexKeepsListeningWhenTheDaemonGoesAwayDuringTheFailureReport(t *testing.T) {
	exits, log := codexStub(t)
	exits("1")
	var away, recovered atomic.Bool
	var waits atomic.Int32
	d := newHookDaemonWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !recovered.Load() {
				switch {
				case strings.HasSuffix(r.URL.Path, "/reported"):
					away.Store(true)
					localapi.StartingOrStopping(w)
					return
				case away.Load() && strings.HasSuffix(r.URL.Path, "/wait"):
					waits.Add(1)
					localapi.StartingOrStopping(w)
					return
				}
			}
			h.ServeHTTP(w, r)
		})
	})
	reader, writer := d.wakeAgent(t, "reader"), d.wakeAgent(t, "writer")
	h := d.wakeHookOf(t, "codex", reader, "s-1")
	d.mail(t, writer, reader)
	until(t, func() bool { return waits.Load() > 0 }, log)
	select {
	case err := <-h.done:
		t.Fatalf("hook ended during outage: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if n := waits.Load(); n > 40 {
		t.Fatalf("%d waits in 150 ms despite backoff", n)
	}

	// The report never arrived, so the original unread mail can wake again.
	exits("0")
	recovered.Store(true)
	quiet(t, h.done)
	if got := strings.Count(log(), "queue\n"); got != wakeTries+1 {
		t.Fatalf("queue attempts = %d", got)
	}
}

func until(t *testing.T, ok func() bool, state func() string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", state())
		}
	}
}
