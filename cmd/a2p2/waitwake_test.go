package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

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
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "1", "--wait", "30")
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
}

func TestSettleNeverWaitsPastTheDeadline(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	start := time.Now()
	d.mailBob(t, "alice", "one")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || time.Since(start) > 10*time.Second {
		t.Fatalf("%q %v after %s", r.out, r.err, time.Since(start))
	}
}

func TestWaitNamesTheAgeOfTheOldestUnreadMessage(t *testing.T) {
	for _, args := range [][]string{{}, {"--json"}} {
		d := newDaemonForCLI(t)
		registerBob(t, d)
		d.mailBob(t, "alice", "first")
		time.Sleep(1100 * time.Millisecond)
		d.mailBob(t, "alice", "second")
		out, _, err := d.run(t, false, "", "wait", append([]string{"--as", "bob", "--wait", "5"}, args...)...)
		if err != nil || !strings.Contains(out, "under 1m") {
			t.Fatalf("%v: %q %v", args, out, err)
		}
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

func TestPrintShowsTheUnreadMessagesAndLeavesThemUnread(t *testing.T) {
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
	d := newDaemonForCLI(t)
	registerBob(t, d)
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
}

func TestWatchWithASettleWindowPrintsOneLinePerBurst(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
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
}

func TestMailWhoseFirstWordIsExcludedNeitherWakesNorGetsMarkedSeen(t *testing.T) {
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
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d := newDaemonForCLI(t)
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
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r, cancel := d.watching(t, "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(1200 * time.Millisecond)
	select {
	case <-r.done:
		t.Fatalf("the watch ended during the outage: exit %d: %v", exitStatus(r.err), r.err)
	default:
	}
	d.startLocalAPI(t)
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
}

func TestAWaitExitsWithTheUpgradeCodeWhenTheDaemonComesBackAsAnotherVersion(t *testing.T) {
	for _, watch := range []bool{false, true} {
		shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
		d := newDaemonForCLI(t)
		registerBob(t, d)
		args := []string{"--as", "bob", "--wait", "5"}
		if watch {
			args = append(args, "--watch")
		}
		r := d.runBackground(t, "wait", args...)
		d.untilListening(t, "bob")
		d.stopLocalAPI(t)
		time.Sleep(200 * time.Millisecond)
		d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
		d.startLocalAPI(t)
		r.finished(t)
		if exitStatus(r.err) != exitDaemonUpgraded || !strings.Contains(r.err.Error(), "the daemon was upgraded; re-run with the new binary") {
			t.Fatalf("watch=%v exit %d: %v", watch, exitStatus(r.err), r.err)
		}
	}
}

func TestAWaitThatMeetsTheSameDaemonVersionAfterARestartKeepsWaiting(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "30")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(200 * time.Millisecond)
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "still here")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "still here") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAWatchStartedWhileTheDaemonIsDownWaitsForItAndDelivers(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.stopLocalAPI(t)
	r, cancel := d.watching(t, "--wait", "60")
	time.Sleep(1200 * time.Millisecond)
	d.startLocalAPI(t)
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
}

func TestAWatchStillExitsWithTheUpgradeCodeWhenTheDaemonReturnsNewAfterALongOutage(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r, _ := d.watching(t, "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(1200 * time.Millisecond)
	d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
	d.startLocalAPI(t)
	r.finished(t)
	if exitStatus(r.err) != exitDaemonUpgraded {
		t.Fatalf("exit %d: %v", exitStatus(r.err), r.err)
	}
}

func TestAFailedWriteAfterSettlingLeavesTheBufferedMailForTheNextWait(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "buffered one")
	d.mailBob(t, "alice", "buffered two")
	d.brokenOut = true
	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "1", "--wait", "10"); exitCode(err) != 1 {
		t.Fatalf("failed write: want exit 1, got %v", err)
	}
	d.brokenOut = false
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
	if err != nil || !strings.Contains(out, "2 unread for bob") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAWatchWithShortRoundsStillReconnectsAcrossTheRoundBoundary(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 10*time.Second)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r, cancel := d.watching(t, "--wait", "1")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(2500 * time.Millisecond)
	d.startLocalAPI(t)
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
}

func TestAnUpgradeAfterTheFirstSettleBatchExitsWithTheUpgradeCodeAndPrintsNothing(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "5", "--wait", "30")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "first batch")
	time.Sleep(700 * time.Millisecond)
	d.stopLocalAPI(t)
	time.Sleep(200 * time.Millisecond)
	d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
	d.startLocalAPI(t)
	r.finished(t)
	if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
		t.Fatalf("exit %d: %v, printed %q", exitStatus(r.err), r.err, r.out)
	}
}

func TestANotifyWaitExitsWithTheUpgradeCodeInsteadOfPrintingThePrompt(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--notify", "--wait", "5")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(200 * time.Millisecond)
	d.h = localapi.Handler(d.s, localapi.Info{Version: "t-next"})
	d.startLocalAPI(t)
	d.mailBob(t, "alice", "after the upgrade")
	r.finished(t)
	if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
		t.Fatalf("exit %d: %v, printed %q", exitStatus(r.err), r.err, r.out)
	}
}

func TestASettledBurstNamesTheOldestAgeAndTheNewestMessageWhateverOrderItArrivedIn(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "1", "--wait", "30", "--json")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "fresh one")
	time.Sleep(300 * time.Millisecond)
	cliClockBehind.Store(int64(51 * time.Hour))
	t.Cleanup(func() { cliClockBehind.Store(0) })
	d.mailBob(t, "carol", "two days old")
	cliClockBehind.Store(0)
	r.finished(t)
	var rep waitReport
	if err := json.Unmarshal([]byte(r.out), &rep); err != nil || rep.Unread != 2 || rep.Oldest != "2d 3h" || rep.Newest == nil || rep.Newest.FirstLine != "fresh one" {
		t.Fatalf("%q %v", r.out, err)
	}
}

func TestAWatchSettleNeverWaitsPastTheRoundDeadline(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r, cancel := d.watching(t, "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	start := time.Now()
	d.mailBob(t, "alice", "early")
	if l := d.nextLine(t); !strings.Contains(l, "1 unread for bob") || time.Since(start) > 6*time.Second {
		t.Fatalf("%q after %s", l, time.Since(start))
	}
	cancel()
	r.finished(t)
}

func TestAWatchWhoseStdoutBreaksExitsOneAtOnceAndLeavesTheMailReportable(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 30*time.Second)
	d := newDaemonForCLI(t)
	registerBob(t, d)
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
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
	if err != nil || !strings.Contains(out, "never shown") {
		t.Fatalf("%q %v", out, err)
	}
}

type flakyDaemon struct {
	onSnapshot  func(string, localapi.InboxReq)
	versionDown atomic.Bool
	version     atomic.Value
	failPeeks   atomic.Bool
	failPeekN   atomic.Int32
	stallPeekAt atomic.Int32
	peeks       atomic.Int32
	failVersion atomic.Int32
	stallFinal  atomic.Bool
	stallProbes atomic.Int32
	swapTo      atomic.Value
	noSnapshot  atomic.Bool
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

func TestMailConfirmedWhileSettlingMakesNoWake(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "2", "--wait", "20")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "read elsewhere")
	time.Sleep(600 * time.Millisecond)
	var page localapi.InboxResp
	if err := d.cl.Call(t.Context(), "inbox", localapi.InboxReq{Agent: bob.ID}, &page); err != nil || len(page.Entries) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	if err := d.cl.Call(t.Context(), "seen", localapi.SeenReq{Agent: bob.ID, Entries: page.SeenEntries()}, nil); err != nil {
		t.Fatal(err)
	}
	r.finished(t)
	if strings.Contains(r.out, "1 unread") || !strings.Contains(r.out, "none of it is unread") || r.err != nil {
		t.Fatalf("a confirmed burst woke the wait or timed it out: %q %v", r.out, r.err)
	}
}

func TestMailArrivingInTheLastMomentsOfTheRoundJoinsTheBurst(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "early")
	time.Sleep(1700 * time.Millisecond)
	d.mailBob(t, "alice", "late")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "2 unread for bob") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAnOutageOfOnlyTheSettlePeekDoesNotEndAWatch(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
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
}

func TestAnOutageOfOnlyTheVersionProbeDoesNotEndAWatch(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	r, cancel := d.watching(t, "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	f.versionDown.Store(true)
	d.startLocalAPI(t)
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
}

func TestTheOutageBackoffGrowsFromTheRetryPauseAndStopsAtItsCap(t *testing.T) {
	a, b := waitRetry, waitRetryCap
	waitRetry, waitRetryCap = 2*time.Second, 30*time.Second
	t.Cleanup(func() { waitRetry, waitRetryCap = a, b })
	want := []time.Duration{2, 4, 8, 16, 30, 30, 30}
	for i, w := range want {
		if got := outageDelay(i); got != w*time.Second {
			t.Fatalf("retry %d: %s, want %s", i, got, w*time.Second)
		}
	}
	if got := outageDelay(1 << 20); got != 30*time.Second {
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
	d, f := newFlakyDaemon(t)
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
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "1", "--wait", "30")
	d.untilListening(t, "bob")
	for _, text := range []string{"one", "two", "three"} {
		d.mailBob(t, "alice", text)
		time.Sleep(700 * time.Millisecond)
	}
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "3 unread for bob") || strings.Count(r.out, "\n") != 1 {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAOneShotSettleRetriesOneFailedPeekAndPrintsTheWholeBurstOnce(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 5*time.Second)
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	f.failPeekN.Store(1)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "1", "--wait", "20")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "one")
	time.Sleep(400 * time.Millisecond)
	d.mailBob(t, "alice", "two")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "2 unread for bob") || strings.Count(r.out, "\n") != 1 {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAStalledLastPeekDoesNotCostTheFinalRead(t *testing.T) {
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	f.stallPeekAt.Store(3)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "3")
	d.untilListening(t, "bob")
	start := time.Now()
	d.mailBob(t, "alice", "one")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || time.Since(start) > 5*time.Second {
		t.Fatalf("after %s: %q %v", time.Since(start), r.out, r.err)
	}
}

func TestSettlingLeavesNoShownReceipt(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "never displayed")
	if out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "1", "--wait", "10"); err != nil || !strings.Contains(out, "1 unread for bob") {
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
}

func TestASnapshotReadRefusesWhatWouldMarkOrThread(t *testing.T) {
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
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	f.stallProbes.Store(-1000000)
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "one")
	for i := 0; i < 200 && f.peeks.Load() < 1; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	f.stallProbes.Store(1000000)
	r.finished(t)
	if r.err == nil || r.out != "" {
		t.Fatalf("out %q err %v", r.out, r.err)
	}
	f.stallProbes.Store(-1000000)
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
	if err != nil || !strings.Contains(out, "1 unread for bob") {
		t.Fatalf("the mail was lost: %q %v", out, err)
	}
}

func TestAVersionProbeStalledThroughTheSettleCutoffThenAnotherBuildExitsSeven(t *testing.T) {
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	f.stallProbes.Store(-1000000)
	f.swapTo.Store("other")
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "one")
	for i := 0; i < 200 && f.peeks.Load() < 1; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	f.stallProbes.Store(1)
	r.finished(t)
	if exitStatus(r.err) != exitDaemonUpgraded || r.out != "" {
		t.Fatalf("exit %d out %q err %v", exitStatus(r.err), r.out, r.err)
	}
}

func TestSettleRefusesBeforeAnyPeekWhenTheDaemonLacksSnapshotReads(t *testing.T) {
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
	d, f := newFlakyDaemon(t)
	f.noSnapshot.Store(true)
	registerBob(t, d)
	_, _, err := d.run(t, false, "", "wait", "--as", "bob", "--settle", "1", "--wait", "2")
	if !localapi.IsVersion(err) || !strings.Contains(err.Error(), "inbox_snapshot") || f.peeks.Load() != 0 {
		t.Fatalf("err %v peeks %d", err, f.peeks.Load())
	}
}

func TestAFinalReadAfterAStalledPeekEndsAtTheRoundDeadline(t *testing.T) {
	d, f := newFlakyDaemon(t)
	registerBob(t, d)
	f.stallPeekAt.Store(2)
	f.stallFinal.Store(true)
	start := time.Now()
	r := d.runBackground(t, "wait", "--as", "bob", "--settle", "60", "--wait", "2")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "one")
	r.finished(t)
	if took := time.Since(start); r.err == nil || took > 2300*time.Millisecond {
		t.Fatalf("after %s: %q %v", took, r.out, r.err)
	}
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

func TestSettleReportsMailReadDuringTheWindowInsteadOfTimingOut(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--print"}, "no matching unread messages"},
		{[]string{"--json"}, `"already_read":true`},
		{[]string{"--print", "--json"}, `"entries":[]`},
	} {
		peeked := make(chan struct{}, 1)
		f := &flakyDaemon{onSnapshot: func(string, localapi.InboxReq) {
			select {
			case peeked <- struct{}{}:
			default:
			}
		}}
		f.version.Store("t")
		d := newDaemonForCLIWith(t, f.wrap)
		bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
		if err != nil {
			t.Fatal(err)
		}
		r := d.runBackground(t, "wait", append([]string{"--as", "bob", "--settle", "2", "--wait", "30"}, tc.args...)...)
		d.untilListening(t, "bob")
		start := time.Now()
		d.mailBob(t, "alice", "read behind the wait")
		select {
		case <-peeked:
		case <-time.After(10 * time.Second):
			t.Fatal("the wait never began settling")
		}
		v, err := d.s.Inbox(t.Context(), bob.ID, "", node.InboxOpts{})
		if err != nil || len(v.Entries) != 1 {
			t.Fatalf("%+v %v", v, err)
		}
		e := v.Entries[0]
		if _, err := d.s.Seen(t.Context(), bob.ID, []store.Read{{Key: e.Key, Version: e.Version, Msg: e.ID}}); err != nil {
			t.Fatal(err)
		}
		r.finished(t)
		if r.err != nil || !strings.Contains(r.out, tc.want) || time.Since(start) > 20*time.Second {
			t.Fatalf("%v: %q %v after %s", tc.args, r.out, r.err, time.Since(start))
		}
	}
}

func TestAWatchedBurstConfirmedWhileSettlingIsSilentAndTheNextOneWakes(t *testing.T) {
	peeked := make(chan struct{}, 1)
	f := &flakyDaemon{onSnapshot: func(string, localapi.InboxReq) {
		select {
		case peeked <- struct{}{}:
		default:
		}
	}}
	f.version.Store("t")
	d := newDaemonForCLIWith(t, f.wrap)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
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
}
