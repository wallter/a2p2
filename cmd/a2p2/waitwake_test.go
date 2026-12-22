package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type handlerTransport struct {
	mu      sync.Mutex
	h       http.Handler
	down    bool
	srvCtx  context.Context
	srvStop context.CancelFunc
	wg      sync.WaitGroup
}

func newHandlerTransport(h http.Handler) *handlerTransport {
	ctx, cancel := context.WithCancel(context.Background())
	return &handlerTransport{h: h, srvCtx: ctx, srvStop: cancel}
}

func (tr *handlerTransport) stop() {
	tr.mu.Lock()
	if tr.down {
		tr.mu.Unlock()
		return
	}
	tr.down = true
	stop := tr.srvStop
	tr.mu.Unlock()
	stop()
	tr.wg.Wait()
}

func (tr *handlerTransport) start(h http.Handler) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if h != nil {
		tr.h = h
	}
	if !tr.down {
		return
	}
	tr.srvCtx, tr.srvStop = context.WithCancel(context.Background())
	tr.down = false
}

func (tr *handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	if tr.down {
		tr.mu.Unlock()
		return nil, &net.OpError{Op: "dial", Net: "unix", Err: syscall.ECONNREFUSED}
	}
	h := tr.h
	srvCtx := tr.srvCtx
	tr.wg.Add(1)
	tr.mu.Unlock()
	defer tr.wg.Done()

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	stop := context.AfterFunc(srvCtx, cancel)
	defer stop()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req.WithContext(ctx))
	if srvCtx.Err() != nil && req.Context().Err() == nil {
		return nil, io.ErrUnexpectedEOF
	}
	if req.Context().Err() != nil {
		return nil, req.Context().Err()
	}
	return rec.Result(), nil
}

type syncOut struct {
	mu     sync.Mutex
	broken bool
	buf    strings.Builder
	line   strings.Builder
	stream chan string
}

func (w *syncOut) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.broken {
		return 0, errors.New("broken pipe")
	}
	w.buf.Write(p)
	if w.stream != nil {
		w.line.Write(p)
		for {
			s := w.line.String()
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				break
			}
			w.stream <- s[:i+1]
			w.line.Reset()
			w.line.WriteString(s[i+1:])
		}
	}
	return len(p), nil
}

func (w *syncOut) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

type syncDaemon struct {
	pace      waitPace
	s         *node.Surface
	cl        *localapi.Client
	tr        *handlerTransport
	h         http.Handler
	ctx       context.Context
	stream    chan string
	brokenOut bool
	behind    atomic.Int64
}

func newSyncDaemon(t *testing.T, wrap func(http.Handler) http.Handler) *syncDaemon {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	d := &syncDaemon{}
	m := node.NewMachine(st, core.DeriveKey(append([]byte{5}, make([]byte, 31)...)), node.MachineOpts{
		Now: func() time.Time { return time.Now().Add(-time.Duration(d.behind.Load())) },
	})
	rooms, err := node.OpenRooms(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := node.NewFiles(rooms, nil, node.FilesOpts{}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	h := localapi.Handler(s, localapi.Info{Version: "t"})
	if wrap != nil {
		h = wrap(h)
	}
	tr := newHandlerTransport(h)
	t.Cleanup(tr.stop)
	d.s, d.h, d.tr, d.cl = s, h, tr, localapi.NewClientWithTransport(tr)
	return d
}

func newSyncFlakyDaemon(t *testing.T) (*syncDaemon, *flakyDaemon) {
	t.Helper()
	f := &flakyDaemon{}
	f.version.Store("t")
	return newSyncDaemon(t, f.wrap), f
}

func (d *syncDaemon) stopLocalAPI() { d.tr.stop() }

func (d *syncDaemon) startLocalAPI() { d.tr.start(d.h) }

func (d *syncDaemon) registerBob(t *testing.T) store.Agent {
	t.Helper()
	a, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (d *syncDaemon) mailBob(t *testing.T, from, text string) string {
	t.Helper()
	a, err := d.s.Register(t.Context(), "test", from, "/w/"+from)
	if err != nil {
		t.Fatal(err)
	}
	m, err := d.s.Send(t.Context(), node.SendInput{Agent: a.ID, Room: "local", Text: text, To: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func (d *syncDaemon) runWait(args ...string) (string, error) {
	base := d.ctx
	if base == nil {
		base = context.Background()
	}
	c := newCmd(base, "wait")
	c.fs.SetOutput(io.Discard)
	c.cl = d.cl
	c.pace = d.pace
	c.noSignals = true
	out := &syncOut{broken: d.brokenOut, stream: d.stream}
	c.out = out
	err := waitCmd(c, args)
	return out.String(), err
}

func (d *syncDaemon) runBackgroundWait(args ...string) *waitRun {
	r := &waitRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.out, r.err = d.runWait(args...)
	}()
	return r
}

func (d *syncDaemon) watching(t *testing.T, args ...string) (*waitRun, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	d.ctx, d.stream = ctx, make(chan string, 64)
	t.Cleanup(cancel)
	return d.runBackgroundWait(append([]string{"--as", "bob", "--watch"}, args...)...), cancel
}

func (d *syncDaemon) untilListening(t *testing.T, label string) {
	t.Helper()
	for range 200 {
		synctest.Wait()
		if d.s.Listening(label) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s never listened", label)
}

func (d *syncDaemon) nextLine(t *testing.T) string {
	t.Helper()
	select {
	case l := <-d.stream:
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("no line was printed")
	}
	return ""
}

func (d *daemonForCLI) watching(t *testing.T, args ...string) (*waitRun, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	d.ctx, d.stream = ctx, make(chan string, 64)
	t.Cleanup(cancel)
	return d.runBackground(t, "wait", append([]string{"--as", "bob", "--watch"}, args...)...), cancel
}

func (d *daemonForCLI) nextLine(t *testing.T) string {
	t.Helper()
	select {
	case l := <-d.stream:
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("no line was printed")
	}
	return ""
}

func TestABurstOfMailWithinTheSettleWindowIsOneWake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--settle", "1", "--wait", "30")
		d.untilListening(t, "bob")
		start := time.Now()
		for _, text := range []string{"one", "two", "three"} {
			d.mailBob(t, "alice", text)
			time.Sleep(300 * time.Millisecond)
		}
		r.finished(t)
		if r.err != nil || strings.Count(r.out, "\n") != 1 || !strings.Contains(r.out, "3 unread for bob") || !strings.Contains(r.out, `"three"`) {
			t.Fatalf("%q %v", r.out, r.err)
		}
		if time.Since(start) < 1500*time.Millisecond {
			t.Fatalf("woke before a quiet second: %s", time.Since(start))
		}
	})
}

func TestSettleNeverWaitsPastTheDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		start := time.Now()
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || time.Since(start) > 2*time.Second {
			t.Fatalf("%q %v after %s", r.out, r.err, time.Since(start))
		}
	})
}

func TestWaitNamesTheAgeOfTheOldestUnreadMessage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{}, {"--json"}} {
		synctest.Test(t, func(t *testing.T) {
			d := newSyncDaemon(t, nil)
			d.registerBob(t)
			d.mailBob(t, "alice", "first")
			time.Sleep(1100 * time.Millisecond)
			d.mailBob(t, "alice", "second")
			out, err := d.runWait(append([]string{"--as", "bob", "--wait", "5"}, args...)...)
			if err != nil || !strings.Contains(out, "under 1m") {
				t.Fatalf("%v: %q %v", args, out, err)
			}
		})
	}
}

func TestAgeTextNamesDaysAndHoursOrHoursAndMinutes(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		30 * time.Second: "under 1m", 7 * time.Minute: "7m", 5*time.Hour + 12*time.Minute: "5h 12m",
		51 * time.Hour: "2d 3h", 48 * time.Hour: "2d",
	} {
		if got := ageText(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

func TestWakeLineIncludesUTCTimestampAndStaleNotice(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 14, 5, 9, 0, time.UTC)
	b := burst{
		unread: 2, toYou: 1,
		newest: localapi.Entry{ID: strings.Repeat("ab", 32), From: "alice@1a2b3c4d", FromThisMachine: true, Text: "hi"},
	}
	got := wakeLine("bob", b, "5m", now)
	want := `2 unread for bob at 14:05:09Z, 1 for you, 1 to the room (newest abababababab from alice@1a2b3c4d [this machine]: "hi", oldest 5m); read them with your inbox tool or a2p2 inbox --as bob (if your inbox is empty, this notice is stale)`
	if got != want {
		t.Fatalf("wakeLine = %q, want %q", got, want)
	}
}

func TestPrintShowsTheUnreadMessagesAndLeavesThemUnread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "please look at this")
	out, serr, err := d.run(t, false, "", "wait", "--as", "bob", "--print", "--wait", "5")
	if err != nil || !strings.Contains(out, "please look at this") || !strings.Contains(serr, "confirm with: a2p2 seen --as bob ") {
		t.Fatalf("%q %q %v", out, serr, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "please look at this") {
		t.Fatalf("the print marked the message seen: %q %v", out, err)
	}
	args := strings.Fields(serr[strings.Index(serr, "a2p2 seen ")+len("a2p2 "):])
	if _, _, err := d.run(t, false, "", "seen", args[1:]...); err != nil {
		t.Fatalf("the printed command failed: %v", err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || strings.Contains(out, "please look at this") {
		t.Fatalf("the printed command did not confirm the message: %q %v", out, err)
	}
}

func TestPrintHonoursJSONAndTheFilters(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "FYI: noise")
	d.mailBob(t, "alice", "DONE: the real one")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--print", "--json", "--not-first", "FYI", "--wait", "5")
	var page localapi.InboxResp
	if err != nil || json.Unmarshal([]byte(out), &page) != nil || len(page.Entries) != 1 || !strings.Contains(page.Entries[0].Text, "DONE") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestWatchPrintsOneLinePerMessageAndKeepsRunningThroughQuietRounds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r, cancel := d.watching(t, "--json", "--wait", "1")
		d.untilListening(t, "bob")
		time.Sleep(1500 * time.Millisecond)
		id := d.mailBob(t, "alice", "first thing")
		var line watchLine
		if err := json.Unmarshal([]byte(d.nextLine(t)), &line); err != nil || line.Count != 1 || line.FirstLine != "first thing" || line.From == "" || line.Room == "" || line.ID != id[:12] || line.Oldest == "" {
			t.Fatalf("%+v %v", line, err)
		}
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "second thing")
		if err := json.Unmarshal([]byte(d.nextLine(t)), &line); err != nil || line.FirstLine != "second thing" || line.Count != 1 {
			t.Fatalf("%+v %v", line, err)
		}
		select {
		case <-r.done:
			t.Fatalf("the watch ended: %q %v", r.out, r.err)
		default:
		}
		cancel()
		r.finished(t)
		if r.err != nil || strings.Count(r.out, "\n") != 2 {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestWatchWithASettleWindowPrintsOneLinePerBurst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r, cancel := d.watching(t, "--settle", "1", "--wait", "30")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		time.Sleep(300 * time.Millisecond)
		d.mailBob(t, "alice", "two")
		if l := d.nextLine(t); !strings.Contains(l, "2 unread for bob") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil || strings.Count(r.out, "\n") != 1 {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestMailWhoseFirstWordIsExcludedNeitherWakesNorGetsMarkedSeen(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "FYI: build finished")
	d.mailBob(t, "alice", "FYI the second")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--not-first", "FYI", "--wait", "1")
	if exitCode(err) != 3 || !strings.Contains(out, "no new unread") {
		t.Fatalf("an excluded message woke the wait: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--not-first", "FYI:")
	if err != nil || !strings.Contains(out, "no matching unread messages") {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || !strings.Contains(out, "build finished") || !strings.Contains(out, "the second") {
		t.Fatalf("an excluded message was marked seen: %q %v", out, err)
	}
}

func TestOtherMailStillWakesAWaitThatExcludesAFirstWord(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--not-first", "FYI", "--wait", "10")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "FYI: noise")
	d.mailBob(t, "alice", "DONE: real")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || !strings.Contains(r.out, "DONE: real") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAWatchReconnectsAfterADaemonRestartAndKeepsPrintingLines(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
	registerBob(t, d)
	r, cancel := d.watching(t, "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(300 * time.Millisecond)
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the restart")
	if l := d.nextLine(t); !strings.Contains(l, "after the restart") {
		t.Fatalf("%q", l)
	}
	cancel()
	r.finished(t)
	if r.err != nil {
		t.Fatal(r.err)
	}
}

func TestAWatchSurvivesADaemonOutageLongerThanTheOldRetryBudgetAndResumesDelivering(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
		d.registerBob(t)
		r, cancel := d.watching(t, "--wait", "60")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		time.Sleep(1200 * time.Millisecond)
		select {
		case <-r.done:
			t.Fatalf("the watch ended during the outage: exit %d: %v", exitStatus(r.err), r.err)
		default:
		}
		d.startLocalAPI()
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "after the long outage")
		if l := d.nextLine(t); !strings.Contains(l, "after the long outage") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

func TestAWaitExitsWithTheUpgradeCodeWhenTheDaemonComesBackAsAnotherVersion(t *testing.T) {
	t.Parallel()
	for _, watch := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			d := newSyncDaemon(t, nil)
			d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
			d.registerBob(t)
			args := []string{"--as", "bob", "--wait", "5"}
			if watch {
				args = append(args, "--watch")
			}
			r := d.runBackgroundWait(args...)
			d.untilListening(t, "bob")
			d.stopLocalAPI()
			time.Sleep(200 * time.Millisecond)
			d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
			d.startLocalAPI()
			r.finished(t)
			if exitStatus(r.err) != exitDaemonUpgraded || !strings.Contains(r.err.Error(), "the daemon was upgraded; re-run with the new binary") {
				t.Fatalf("watch=%v exit %d: %v", watch, exitStatus(r.err), r.err)
			}
		})
	}
}

func TestAWaitThatMeetsTheSameDaemonVersionAfterARestartKeepsWaiting(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--wait", "30")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		time.Sleep(200 * time.Millisecond)
		d.startLocalAPI()
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "still here")
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "still here") {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAWatchStartedWhileTheDaemonIsDownWaitsForItAndDelivers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
		d.registerBob(t)
		d.stopLocalAPI()
		r, cancel := d.watching(t, "--wait", "60")
		time.Sleep(1200 * time.Millisecond)
		d.startLocalAPI()
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "after the late start")
		if l := d.nextLine(t); !strings.Contains(l, "after the late start") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

func TestAWatchStillExitsWithTheUpgradeCodeWhenTheDaemonReturnsNewAfterALongOutage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
		d.registerBob(t)
		r, _ := d.watching(t, "--wait", "60")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		time.Sleep(1200 * time.Millisecond)
		d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
		d.startLocalAPI()
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded {
			t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
		}
	})
}

func TestAFailedWriteAfterSettlingLeavesTheBufferedMailForTheNextWait(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		d.mailBob(t, "alice", "buffered one")
		d.mailBob(t, "alice", "buffered two")
		d.brokenOut = true
		if _, err := d.runWait("--as", "bob", "--settle", "1", "--wait", "10"); exitCode(err) != 1 {
			t.Fatalf("failed write: want exit 1, got %v", err)
		}
		d.brokenOut = false
		out, err := d.runWait("--as", "bob", "--wait", "5")
		if err != nil || !strings.Contains(out, "2 unread for bob") {
			t.Fatalf("%q %v", out, err)
		}
	})
}

func TestAWatchWithShortRoundsStillReconnectsAcrossTheRoundBoundary(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 10*time.Second)
		d.registerBob(t)
		r, cancel := d.watching(t, "--wait", "1")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		time.Sleep(2500 * time.Millisecond)
		d.startLocalAPI()
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "after a long outage")
		if l := d.nextLine(t); !strings.Contains(l, "after a long outage") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

func TestAnUpgradeAfterTheFirstSettleBatchExitsWithTheUpgradeCodeAndPrintsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--settle", "5", "--wait", "30")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "first batch")
		time.Sleep(700 * time.Millisecond)
		d.stopLocalAPI()
		time.Sleep(200 * time.Millisecond)
		d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
		d.startLocalAPI()
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
			t.Fatalf("exit %d: %v, printed %q", exitStatus(r.err), r.err, r.out)
		}
	})
}

func TestAPlainWaitExitsWithTheUpgradeCodeInsteadOfReportingMail(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--wait", "5")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		time.Sleep(200 * time.Millisecond)
		d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
		d.startLocalAPI()
		d.mailBob(t, "alice", "after the upgrade")
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
			t.Fatalf("exit %d: %v, printed %q", exitStatus(r.err), r.err, r.out)
		}
	})
}

func TestASettledBurstNamesTheOldestAgeAndTheNewestMessageWhateverOrderItArrivedIn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--settle", "1", "--wait", "30", "--json")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "fresh one")
		time.Sleep(300 * time.Millisecond)
		d.behind.Store(int64(51 * time.Hour))
		d.mailBob(t, "carol", "two days old")
		d.behind.Store(0)
		r.finished(t)
		var rep waitReport
		if err := json.Unmarshal([]byte(r.out), &rep); err != nil || rep.Unread != 2 || rep.Oldest != "2d 3h" || rep.Newest == nil || rep.Newest.FirstLine != "fresh one" {
			t.Fatalf("%q %v", r.out, err)
		}
	})
}

func TestAWatchSettleNeverWaitsPastTheRoundDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		start := time.Now()
		r, cancel := d.watching(t, "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "early")
		if l := d.nextLine(t); !strings.Contains(l, "1 unread for bob") || time.Since(start) > 2*time.Second {
			t.Fatalf("%q after %s", l, time.Since(start))
		}
		cancel()
		r.finished(t)
	})
}

func TestAWatchWhoseStdoutBreaksExitsOneAtOnceAndLeavesTheMailReportable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 30*time.Second)
		d.registerBob(t)
		d.brokenOut = true
		r, _ := d.watching(t, "--wait", "60")
		d.untilListening(t, "bob")
		start := time.Now()
		d.mailBob(t, "alice", "never shown")
		r.finished(t)
		if exitStatus(r.err) != 1 || time.Since(start) > 5*time.Second {
			t.Fatalf("exit %d after %s: %v", exitStatus(r.err), time.Since(start), r.err)
		}
		d.brokenOut = false
		d.ctx, d.stream = nil, nil
		out, err := d.runWait("--as", "bob", "--wait", "5")
		if err != nil || !strings.Contains(out, "never shown") {
			t.Fatalf("%q %v", out, err)
		}
	})
}

type flakyDaemon struct {
	onSnapshot   func(string, localapi.InboxReq)
	versionDown  atomic.Bool
	version      atomic.Value
	failPeeks    atomic.Bool
	failPeekN    atomic.Int32
	stallPeekAt  atomic.Int32
	peeks        atomic.Int32
	failVersion  atomic.Int32
	stallFinal   atomic.Bool
	releaseFinal <-chan struct{}
	stallProbes  atomic.Int32
	swapTo       atomic.Value
	noSnapshot   atomic.Bool
}

func (f *flakyDaemon) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case f.noSnapshot.Load() && (r.URL.Path == localapi.Prefix+"register" || r.URL.Path == localapi.Prefix+"status"):
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var m map[string]any
			if json.Unmarshal(rec.Body.Bytes(), &m) != nil {
				http.Error(w, "bad", http.StatusInternalServerError)
				return
			}
			var kept []any
			feats, _ := m["features"].([]any)
			for _, x := range feats {
				if x != localapi.FeatureInboxSnapshot {
					kept = append(kept, x)
				}
			}
			m["features"] = kept
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(m)
			return
		case r.URL.Path == localapi.VersionPath && f.stallProbes.Add(-1) >= 0:
			if v, ok := f.swapTo.Load().(string); ok {
				f.version.Store(v)
			}
			select {
			case <-r.Context().Done():
			case <-time.After(30 * time.Second):
			}
			return
		case r.URL.Path == localapi.VersionPath:
			if f.versionDown.Load() || f.failVersion.Add(-1) >= 0 {
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"version":"`+f.version.Load().(string)+`","api_prefix":"/v2/"}`)
			return
		case r.URL.Path == localapi.Prefix+"inbox" || r.URL.Path == localapi.Prefix+"inbox_wait":
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var q localapi.InboxReq
			if json.Unmarshal(body, &q) == nil && q.Snapshot {
				if f.onSnapshot != nil {
					f.onSnapshot(r.URL.Path, q)
				}
				n := f.peeks.Add(1)
				if f.failPeeks.Load() || f.failPeekN.Add(-1) >= 0 {
					http.Error(w, `{"error":"busy","code":"unavailable","retryable":true}`, http.StatusServiceUnavailable)
					return
				}
				if at := f.stallPeekAt.Load(); at > 0 && n >= at {
					select {
					case <-r.Context().Done():
					case <-time.After(30 * time.Second):
					}
					return
				}
			}
		case r.URL.Path == localapi.Prefix+"inbox_mark" && f.stallFinal.Load():
			body, _ := io.ReadAll(r.Body)
			var q localapi.InboxReq
			if json.Unmarshal(body, &q) == nil && q.WaitMS == 0 {
				if f.releaseFinal != nil {
					<-f.releaseFinal
					return
				}
				select {
				case <-r.Context().Done():
				case <-time.After(30 * time.Second):
				}
				return
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
		}
		h.ServeHTTP(w, r)
	})
}

func newFlakyDaemon(t *testing.T) (*daemonForCLI, *flakyDaemon) {
	f := &flakyDaemon{}
	f.version.Store("t")
	return newDaemonForCLIWith(t, f.wrap), f
}

func TestMailArrivingInTheLastMomentsOfTheRoundJoinsTheBurst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "early")
		time.Sleep(1700 * time.Millisecond)
		d.mailBob(t, "alice", "late")
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "2 unread for bob") {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAnOutageOfOnlyTheSettlePeekDoesNotEndAWatch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
		d.registerBob(t)
		f.failPeeks.Store(true)
		r, cancel := d.watching(t, "--settle", "1", "--wait", "60")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		time.Sleep(1200 * time.Millisecond)
		f.failPeeks.Store(false)
		if l := d.nextLine(t); !strings.Contains(l, "one") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

func TestAnOutageOfOnlyTheVersionProbeDoesNotEndAWatch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 300*time.Millisecond)
		d.registerBob(t)
		r, cancel := d.watching(t, "--wait", "60")
		d.untilListening(t, "bob")
		d.stopLocalAPI()
		f.versionDown.Store(true)
		d.startLocalAPI()
		time.Sleep(1200 * time.Millisecond)
		f.versionDown.Store(false)
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "after the probe came back")
		if l := d.nextLine(t); !strings.Contains(l, "after the probe came back") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

func TestTheOutageBackoffGrowsFromTheRetryPauseAndStopsAtItsCap(t *testing.T) {
	t.Parallel()
	pace := waitPace{retry: 2 * time.Second, retryCap: 30 * time.Second}
	want := []time.Duration{2, 4, 8, 16, 30, 30, 30}
	for i, w := range want {
		if got := pace.outageDelay(i); got != w*time.Second {
			t.Fatalf("retry %d: %s, want %s", i, got, w*time.Second)
		}
	}
	if got := pace.outageDelay(1 << 20); got != 30*time.Second {
		t.Fatalf("a long outage waits %s", got)
	}
}

func TestTheDefaultWaitIsTheLongestAWaitCanBe(t *testing.T) {
	t.Parallel()
	if time.Duration(waitDefault)*time.Second != inboxWaitMax {
		t.Fatalf("default %d s, max %s", waitDefault, inboxWaitMax)
	}
	if _, err := inboxWait(waitDefault); err != nil {
		t.Fatal(err)
	}
	if _, err := inboxWait(waitDefault + 1); err == nil {
		t.Fatal("more than the default was accepted")
	}
}

func TestAStalledFinalReadIsBoundedByTheRoundDeadline(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.releaseFinal = release
	registerBob(t, d)
	f.stallFinal.Store(true)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	start := time.Now()
	d.mailBob(t, "alice", "one")
	r.finished(t)
	if r.err == nil || r.out != "" || time.Since(start) > 3500*time.Millisecond {
		t.Fatalf("after %s: %q %v", time.Since(start), r.out, r.err)
	}
}

func TestTheNotFirstFeatureIsAnnounced(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	var st localapi.Status
	if err := d.cl.Call(t.Context(), "status", localapi.StatusReq{}, &st); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{localapi.FeatureInboxNotFirst} {
		found := false
		for _, f := range st.Features {
			found = found || f == want
		}
		if !found {
			t.Errorf("%s missing from %v", want, st.Features)
		}
	}
}

func TestEachNewMessageRestartsTheQuietWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		d.registerBob(t)
		r := d.runBackgroundWait("--as", "bob", "--settle", "1", "--wait", "30")
		d.untilListening(t, "bob")
		for _, text := range []string{"one", "two", "three"} {
			d.mailBob(t, "alice", text)
			time.Sleep(700 * time.Millisecond)
		}
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "3 unread for bob") || strings.Count(r.out, "\n") != 1 {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAOneShotSettleRetriesOneFailedPeekAndPrintsTheWholeBurstOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.pace = shortTurns(time.Second, 20*time.Millisecond, 5*time.Second)
		d.registerBob(t)
		f.failPeekN.Store(1)
		r := d.runBackgroundWait("--as", "bob", "--settle", "1", "--wait", "20")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		time.Sleep(400 * time.Millisecond)
		d.mailBob(t, "alice", "two")
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "2 unread for bob") || strings.Count(r.out, "\n") != 1 {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAStalledLastPeekDoesNotCostTheFinalRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		f.stallPeekAt.Store(3)
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "3")
		d.untilListening(t, "bob")
		start := time.Now()
		d.mailBob(t, "alice", "one")
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || time.Since(start) > 5*time.Second {
			t.Fatalf("after %s: %q %v", time.Since(start), r.out, r.err)
		}
	})
}

func TestSettlingLeavesNoShownReceipt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newSyncDaemon(t, nil)
		bob := d.registerBob(t)
		d.mailBob(t, "alice", "never displayed")
		if out, err := d.runWait("--as", "bob", "--settle", "1", "--wait", "10"); err != nil || !strings.Contains(out, "1 unread for bob") {
			t.Fatalf("%q %v", out, err)
		}
		var page localapi.InboxResp
		if err := d.cl.Call(t.Context(), "inbox_wait", localapi.InboxReq{Agent: bob.ID, Snapshot: true}, &page); err != nil || len(page.Entries) != 1 {
			t.Fatalf("%+v %v", page, err)
		}
		var seen localapi.SeenResp
		entries := []localapi.SeenEntry{{Key: page.Entries[0].Key, Version: page.Entries[0].Version}}
		if err := d.cl.Call(t.Context(), "seen", localapi.SeenReq{Agent: bob.ID, Entries: entries}, &seen); err != nil {
			t.Fatal(err)
		}
		if len(seen.Results) != 1 || seen.Results[0].OK || seen.Results[0].Reason != "not_shown" {
			t.Fatalf("a message nobody displayed counts as shown: %+v", seen)
		}
	})
}

func TestASnapshotReadRefusesWhatWouldMarkOrThread(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []localapi.InboxReq{{Agent: bob.ID, Snapshot: true, Level: "all"}, {Agent: bob.ID, Snapshot: true, MaxBytes: 1024}, {Agent: bob.ID, Snapshot: true, Thread: "x"}} {
		if err := d.cl.Call(t.Context(), "inbox_wait", q, nil); err == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	if err := d.cl.Call(t.Context(), "inbox_mark", localapi.InboxReq{Agent: bob.ID, Snapshot: true, WaitMark: true}, nil); err == nil {
		t.Error("accepted a marked snapshot")
	}
}

func TestAVersionProbeStalledThroughTheSettleCutoffPrintsAndCommitsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		f.stallProbes.Store(-1000000)
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		for i := 0; i < 200 && f.peeks.Load() < 1; i++ {
			synctest.Wait()
			if f.peeks.Load() >= 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		f.stallProbes.Store(1000000)
		r.finished(t)
		if r.err == nil || r.out != "" {
			t.Fatalf("out %q err %v", r.out, r.err)
		}
		f.stallProbes.Store(-1000000)
		out, err := d.runWait("--as", "bob", "--wait", "5")
		if err != nil || !strings.Contains(out, "1 unread for bob") {
			t.Fatalf("the mail was lost: %q %v", out, err)
		}
	})
}

func TestAVersionProbeStalledThroughTheSettleCutoffThenAnotherBuildExitsSeven(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		f.stallProbes.Store(-1000000)
		f.swapTo.Store("other")
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		for i := 0; i < 200 && f.peeks.Load() < 1; i++ {
			synctest.Wait()
			if f.peeks.Load() >= 1 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		f.stallProbes.Store(1)
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
			t.Fatalf("exit %d out %q err %v", exitStatus(r.err), r.out, r.err)
		}
	})
}

func TestSettleRefusesBeforeAnyPeekWhenTheDaemonLacksSnapshotReads(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	f.noSnapshot.Store(true)
	registerBob(t, d)
	d.mailBob(t, "alice", "one")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "1", "--wait", "5")
	if !localapi.IsVersion(err) || out != "" || !strings.Contains(err.Error(), "inbox_snapshot") || !strings.Contains(err.Error(), "a2p2 stop") || f.peeks.Load() != 0 {
		t.Fatalf("out %q err %v peeks %d", out, err, f.peeks.Load())
	}
}

func TestQuietSettleOnADaemonWithoutSnapshotReadsRefusesBeforeAnyRead(t *testing.T) {
	t.Parallel()
	d, f := newFlakyDaemon(t)
	f.noSnapshot.Store(true)
	registerBob(t, d)
	_, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "1", "--wait", "2")
	if !localapi.IsVersion(err) || !strings.Contains(err.Error(), "inbox_snapshot") || f.peeks.Load() != 0 {
		t.Fatalf("err %v peeks %d", err, f.peeks.Load())
	}
}

func TestAFinalReadAfterAStalledPeekEndsAtTheRoundDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		f.stallPeekAt.Store(2)
		f.stallFinal.Store(true)
		start := time.Now()
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "2")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "one")
		r.finished(t)
		if took := time.Since(start); r.err == nil || took > 2300*time.Millisecond {
			t.Fatalf("after %s: %q %v", took, r.out, r.err)
		}
	})
}

func TestAStartupFailureThatIsNotAnOutageIsNotRetried(t *testing.T) {
	t.Parallel()
	err := startupError(errors.New("a2p2 home is not a directory"))
	if localapi.RefusalOf(err).Code == node.ErrorUnavailable || exitStatus(err) != 2 {
		t.Fatalf("exit %d: %+v", exitStatus(err), err)
	}
	if err := startupError(errors.New("daemon not reachable")); localapi.RefusalOf(err).Code != node.ErrorUnavailable {
		t.Fatalf("an unreachable daemon is an outage: %+v", err)
	}
}

// settlingWait starts a wait for bob, mails it and returns once it settles.
func settlingWait(t *testing.T, args ...string) (*syncDaemon, store.Agent, *waitRun) {
	t.Helper()
	peeked := make(chan struct{}, 1)
	f := &flakyDaemon{onSnapshot: func(string, localapi.InboxReq) {
		select {
		case peeked <- struct{}{}:
		default:
		}
	}}
	f.version.Store("t")
	d := newSyncDaemon(t, f.wrap)
	bob := d.registerBob(t)
	r := d.runBackgroundWait(append([]string{"--as", "bob", "--settle", "2", "--wait", "15"}, args...)...)
	d.untilListening(t, "bob")
	// A printing wait has already looked once, before it began to listen.
	select {
	case <-peeked:
	default:
	}
	d.mailBob(t, "alice", "taken behind the wait")
	select {
	case <-peeked:
	case <-time.After(10 * time.Second):
		t.Fatal("the wait never began settling")
	}
	return d, bob, r
}

// readAll is the agent reading and confirming its mail while the wait settles.
func (d *syncDaemon) readAll(t *testing.T, agent store.Agent) {
	t.Helper()
	v, err := d.s.Inbox(t.Context(), agent.ID, "", node.InboxOpts{})
	if err != nil || len(v.Entries) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	e := v.Entries[0]
	if _, err := d.s.Seen(t.Context(), agent.ID, []store.Read{{Key: e.Key, Version: e.Version, Msg: e.ID}}); err != nil {
		t.Fatal(err)
	}
}

func TestAWaitWhoseMailIsReadWhileItSettlesKeepsWaitingForNewMail(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"--print"}, {"--json"}, {"--print", "--json"}} {
		synctest.Test(t, func(t *testing.T) {
			d, bob, r := settlingWait(t, args...)
			d.readAll(t, bob)
			time.Sleep(5 * time.Second)
			select {
			case <-r.done:
				t.Fatalf("%v: woke for mail already read: %q %v", args, r.out, r.err)
			default:
			}
			d.mailBob(t, "alice", "the next one")
			r.finished(t)
			if r.err != nil || !strings.Contains(r.out, "the next one") || strings.Contains(r.out, "behind the wait") {
				t.Fatalf("%v: %q %v", args, r.out, r.err)
			}
		})
	}
}

func TestAWaitWhoseMailIsReadWhileItSettlesStillEndsAtItsTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		d, bob, r := settlingWait(t)
		d.readAll(t, bob)
		r.finished(t)
		took := time.Since(start)
		if !errors.Is(r.err, errWaitRanOut) || !strings.Contains(r.out, "no new unread messages for bob (waited 15 s)") {
			t.Fatalf("%q %v", r.out, r.err)
		}
		if took < 14*time.Second || took > 16*time.Second {
			t.Fatalf("the timeout is of the whole wait, not of each round: %s", took)
		}
	})
}

// Another wait of the same agent reports the mail but nobody has read it:
// --print still has its text to give (D172).
func TestAPrintingWaitShowsMailThatAnotherWaitReportedWhileItSettled(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, _, r := settlingWait(t, "--print")
		if out, err := d.runWait("--as", "bob", "--wait", "5"); err != nil || !strings.Contains(out, "1 unread for bob") {
			t.Fatalf("the other wait: %q %v", out, err)
		}
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "taken behind the wait") {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAWatchedBurstConfirmedWhileSettlingIsSilentAndTheNextOneWakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		peeked := make(chan struct{}, 1)
		f := &flakyDaemon{onSnapshot: func(string, localapi.InboxReq) {
			select {
			case peeked <- struct{}{}:
			default:
			}
		}}
		f.version.Store("t")
		d := newSyncDaemon(t, f.wrap)
		bob := d.registerBob(t)
		r, cancel := d.watching(t, "--settle", "1", "--wait", "30")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "taken elsewhere")
		select {
		case <-peeked:
		case <-time.After(10 * time.Second):
			t.Fatal("the watch never began settling")
		}
		v, err := d.s.Inbox(t.Context(), bob.ID, "", node.InboxOpts{})
		if err != nil || len(v.Entries) != 1 {
			t.Fatalf("%+v %v", v, err)
		}
		e := v.Entries[0]
		if _, err := d.s.Seen(t.Context(), bob.ID, []store.Read{{Key: e.Key, Version: e.Version, Msg: e.ID}}); err != nil {
			t.Fatal(err)
		}
		select {
		case l := <-d.stream:
			t.Fatalf("a confirmed burst woke the watch: %q", l)
		case <-time.After(2500 * time.Millisecond):
		}
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "second")
		if l := d.nextLine(t); !strings.Contains(l, "second") {
			t.Fatalf("%q", l)
		}
		cancel()
		r.finished(t)
		if r.err != nil {
			t.Fatal(r.err)
		}
	})
}

// otherWait is a second wait of the same agent: it takes the report, so the
// settling wait's final read is empty.
func (d *syncDaemon) otherWait(t *testing.T) {
	t.Helper()
	if out, err := d.runWait("--as", "bob", "--wait", "5"); err != nil {
		t.Fatalf("the other wait: %q %v", out, err)
	}
}

func TestAPrintingWaitSeesNewMailBehindTwoHundredReportedMessages(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		for i := range node.MaxInboxLimit {
			d.mailBob(t, "alice", fmt.Sprintf("old %d", i))
			time.Sleep(time.Millisecond)
		}
		d.otherWait(t)
		peeked := make(chan struct{}, 1)
		f.onSnapshot = func(string, localapi.InboxReq) {
			select {
			case peeked <- struct{}{}:
			default:
			}
		}
		r := d.runBackgroundWait("--as", "bob", "--settle", "2", "--wait", "15", "--print")
		d.untilListening(t, "bob")
		select {
		case <-peeked:
		default:
		}
		d.mailBob(t, "alice", "message 201")
		<-peeked
		d.otherWait(t)
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "more unread") {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestAPrintingWaitShowsMailThatArrivedAfterTheMailThatWokeItWasRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, bob, r := settlingWait(t, "--print")
		d.readAll(t, bob)
		d.mailBob(t, "alice", "came during the settle")
		d.otherWait(t)
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, "came during the settle") {
			t.Fatalf("%q %v", r.out, r.err)
		}
	})
}

func TestTheLastLookOfAPrintingWaitEndsAtItsDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, f := newSyncFlakyDaemon(t)
		d.registerBob(t)
		start := time.Now()
		r := d.runBackgroundWait("--as", "bob", "--settle", "60", "--wait", "3", "--print")
		d.untilListening(t, "bob")
		d.mailBob(t, "alice", "reported elsewhere")
		time.Sleep(time.Second)
		d.otherWait(t)
		// Every look from here on stalls, past the settle's own cutoff.
		time.Sleep(time.Until(start.Add(3*time.Second - 500*time.Millisecond)))
		f.stallPeekAt.Store(1)
		r.finished(t)
		if took := time.Since(start); took > 3*time.Second+100*time.Millisecond {
			t.Fatalf("the wait outlived its deadline: %s, %q %v", took, r.out, r.err)
		}
	})
}
