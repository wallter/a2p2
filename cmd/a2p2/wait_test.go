package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// D118: a2p2 wait. Each test names its scenario and runs the command.

// stopLocalAPI stops the daemon's local API, as a restart does: calls in
// flight fail and the socket is gone until startLocalAPI.
func (d *daemonForCLI) stopLocalAPI(t *testing.T) {
	t.Helper()
	d.srv.Close()
	os.Remove(d.sock)
}

func (d *daemonForCLI) startLocalAPI(t *testing.T) {
	t.Helper()
	l, err := net.Listen("unix", d.sock)
	if err != nil {
		t.Fatal(err)
	}
	d.srv = &http.Server{Handler: d.h}
	go d.srv.Serve(l)
	t.Cleanup(func() { d.srv.Close() })
}

type waitRun struct {
	out, serr string
	err       error
	done      chan struct{}
}

// runBackground starts the command and returns at once.
func (d *daemonForCLI) runBackground(t *testing.T, name string, args ...string) *waitRun {
	r := &waitRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.out, r.serr, r.err = d.run(t, false, "", name, args...)
	}()
	return r
}

func (r *waitRun) finished(t *testing.T) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the command did not end")
	}
}

func (d *daemonForCLI) untilListening(t *testing.T, label string) {
	t.Helper()
	for i := 0; i < 2000 && !d.s.Listening(label); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if !d.s.Listening(label) {
		t.Fatalf("%s never listened", label)
	}
}

func (d *daemonForCLI) mailBob(t *testing.T, from, text string) string {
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

func registerBob(t *testing.T, d *daemonForCLI) {
	t.Helper()
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
}

func TestWaitEndsOnNewMailWithOneLineAndListensWhileItWaits(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "60")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "first line of the report\nsecond line")
	r.finished(t)
	if r.err != nil || strings.Count(r.out, "\n") != 1 || !strings.Contains(r.out, "1 unread for bob (newest ") ||
		!strings.Contains(r.out, "from alice@") || !strings.Contains(r.out, "first line of the report") || strings.Contains(r.out, "second line") ||
		!strings.Contains(r.out, "a2p2 inbox --as bob") {
		t.Fatalf("%q %v", r.out, r.err)
	}
	if d.s.Listening("bob") {
		t.Fatal("still listening after the wait ended")
	}
}

func TestWaitJSONNamesTheNewestAndCutsTheFirstLine(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "old")
	d.mailBob(t, "alice", strings.Repeat("x", 100))
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--json")
	var got struct {
		Unread int `json:"unread"`
		Newest struct {
			ID        string `json:"id"`
			From      string `json:"from"`
			FirstLine string `json:"first_line"`
		} `json:"newest"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Unread != 2 || got.Newest.ID == "" ||
		!strings.HasPrefix(got.Newest.From, "alice@") || got.Newest.FirstLine != strings.Repeat("x", 60)+"…" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestWaitJSONTimeoutCountsOnlyUnreportedMail(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	const text = "<build> & still unread"
	d.mailBob(t, "alice", text)
	wait := func() (string, string, error) {
		return d.run(t, false, "", "wait", "--as", "bob", "--wait", "1", "--json")
	}
	out, _, err := wait()
	var report waitReport
	if err != nil || json.Unmarshal([]byte(out), &report) != nil || report.Unread != 1 ||
		report.Newest == nil || report.Newest.FirstLine != text || !strings.Contains(out, text) {
		t.Fatalf("first report: %q %v", out, err)
	}
	out, stderr, err := wait()
	if exitCode(err) != 3 || out != `{"unread":0,"newest":null}`+"\n" || stderr != "" {
		t.Fatalf("timeout: %q stderr %q %v", out, stderr, err)
	}
	if out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek"); err != nil || !strings.Contains(out, text) {
		t.Fatalf("expected mail to remain unread: %q %v", out, err)
	}
}

func TestRearmedWaitDoesNotFireOnTheSameMailButFiresOnNewer(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "one")
	if out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5"); err != nil || !strings.Contains(out, `"one"`) {
		t.Fatalf("first: %q %v", out, err)
	}
	// Still unread, but already reported.
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if exitCode(err) != 3 || !strings.Contains(out, "no new unread messages for bob") {
		t.Fatalf("re-armed: %q %v", out, err)
	}
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "60")
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "two")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "1 unread for bob") || !strings.Contains(r.out, `"two"`) {
		t.Fatalf("newer: %q %v", r.out, r.err)
	}
}

func TestWaitCountsOnlyMailPassingTheFilters(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "carol", "chatter")
	d.mailBob(t, "alice", "BLOCKED: stuck")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1", "--from", "carol", "--first", "DONE")
	if exitCode(err) != 3 {
		t.Fatalf("no match should time out: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--first", "BLOCKED:")
	if err != nil || !strings.Contains(out, "1 unread for bob") || !strings.Contains(out, "BLOCKED: stuck") {
		t.Fatalf("first: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--from", "carol")
	if err != nil || !strings.Contains(out, "chatter") {
		t.Fatalf("from: %q %v", out, err)
	}
}

func TestWaitExitsThreeWhenTheTimeRunsOutAndRefusesBadUsage(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if exitCode(err) != 3 || strings.Count(out, "\n") != 1 || !strings.Contains(out, "waited 1 s") {
		t.Fatalf("%q %v", out, err)
	}
	for _, args := range [][]string{{"--wait", "0"}, {"--wait", "604801"}, {"extra"}} {
		if _, _, err := d.run(t, false, "", "wait", append([]string{"--as", "bob"}, args...)...); exitCode(err) != 2 {
			t.Fatalf("%v: exit %d (%v)", args, exitCode(err), err)
		}
	}
}

func TestWaitMarksNothingSeen(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	const text = "<build> & still unread"
	d.mailBob(t, "alice", text)
	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob")
	if err != nil || !strings.Contains(out, "still unread") {
		t.Fatalf("the wait marked it seen: %q %v", out, err)
	}
}

// restartDaemon stops the local API, rebuilds the machine, rooms and surface
// over the same store (a new process: the in-memory marks are gone) and
// serves it on the same socket.
func (d *daemonForCLI) restartDaemon(t *testing.T) {
	t.Helper()
	d.stopLocalAPI(t)
	m := node.NewMachine(d.st, derive(append([]byte{5}, make([]byte, 31)...)), node.MachineOpts{})
	rooms, err := node.OpenRooms(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(t.Context(), m, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	d.s, d.rooms, d.h = s, rooms, localapi.Handler(s, d.info)
	d.startLocalAPI(t)
}

func TestAfterADaemonRestartTheFirstWaitReportsStillUnreadMailOnceAndTheNextSuppressesIt(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "left unread")
	if out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5"); err != nil || !strings.Contains(out, "left unread") {
		t.Fatalf("before: %q %v", out, err)
	}
	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1"); exitCode(err) != 3 {
		t.Fatalf("not suppressed before the restart: %v", err)
	}
	d.restartDaemon(t)
	if out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5"); err != nil || !strings.Contains(out, "1 unread for bob") {
		t.Fatalf("after the restart: %q %v", out, err)
	}
	if out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1"); exitCode(err) != 3 {
		t.Fatalf("reported twice after the restart: %q %v", out, err)
	}
}

func TestWaitNamesTheExactNewestAndTotalOverMoreThanOnePage(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	var last string
	n := node.DefaultInboxLimit + 7
	for i := 0; i < n; i++ {
		last = d.mailBob(t, "alice", "m")
	}
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--json")
	var got struct {
		Unread int `json:"unread"`
		Newest struct {
			ID string `json:"id"`
		} `json:"newest"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Unread != n || got.Newest.ID == "" || got.Newest.ID != last {
		t.Fatalf("%q %v (want %d, newest %s)", out, err, n, last)
	}
}

func TestWaitSurvivesADaemonRestartAndStillEndsOnMail(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(150 * time.Millisecond)
	select {
	case <-r.done:
		t.Fatalf("the wait ended with the daemon: %q %v", r.out, r.err)
	default:
	}
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the restart")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "after the restart") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestInboxPeekWaitSurvivesADaemonRestartToo(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "inbox", "--as", "bob", "--peek", "--wait", "60")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(150 * time.Millisecond)
	d.startLocalAPI(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the restart")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "after the restart") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestWaitExitsTwoWhenTheDaemonStaysAwayForTheWholeWait(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "2")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	r.finished(t)
	if exitCode(r.err) != 2 {
		t.Fatalf("exit %d: %v", exitCode(r.err), r.err)
	}
}

// markDaemon advertises both features and has no inbox_mark route.
type markDaemon struct{ routes []string }

func (f *markDaemon) CallRaw(_ context.Context, name string, _ any, resp any) ([]byte, error) {
	f.routes = append(f.routes, name)
	if name == "status" {
		b, _ := json.Marshal(localapi.Status{Features: []string{localapi.FeatureInboxFilters, localapi.FeatureWaitMark}})
		return b, json.Unmarshal(b, resp)
	}
	return nil, &localapi.Error{Msg: "no such call", Unknown: true}
}

// answersWithoutNewest is a daemon that ignores the mark: it has the route and answers entries without newest.
type answersWithoutNewest struct{ markDaemon }

func (f *answersWithoutNewest) CallRaw(ctx context.Context, name string, q any, resp any) ([]byte, error) {
	if name == "status" {
		return f.markDaemon.CallRaw(ctx, name, q, resp)
	}
	f.routes = append(f.routes, name)
	b := []byte(`{"entries":[],"waiting":[],"unread":1}`)
	return b, json.Unmarshal(b, resp)
}

func TestWaitIsRefusedByAnOlderDaemon(t *testing.T) {
	ride := waitRide{Any: true, Forever: true}
	// A partial list in registration must also refuse before any wait call.
	for _, features := range [][]string{{}, {localapi.FeatureWaitMark}, {localapi.FeatureInboxFilters}} {
		f := &markDaemon{}
		_, _, err := readInboxRide(t.Context(), f, localapi.InboxReq{WaitMark: true}, time.Second, waitRide{Features: features})
		if err != errDaemonOlder || len(f.routes) != 0 {
			t.Fatalf("features %v: routes %v, err %v", features, f.routes, err)
		}
	}
	// Without the feature: refused before any wait call.
	f := &fakeInbox{features: [][]string{{localapi.FeatureInboxFilters}}}
	if _, _, err := readInboxRide(context.Background(), f, localapi.InboxReq{WaitMark: true}, 5*time.Second, ride); err == nil || !strings.Contains(err.Error(), "the daemon is older: restart it") || f.inboxes != 0 {
		t.Fatalf("%v, inbox calls %d", err, f.inboxes)
	}
	// With both features but no marked route (404): the route is called and refused.
	m := &markDaemon{}
	if _, _, err := readInboxRide(context.Background(), m, localapi.InboxReq{WaitMark: true}, 5*time.Second, ride); err == nil || !strings.Contains(err.Error(), "restart it") ||
		m.routes[len(m.routes)-1] != "inbox_mark" {
		t.Fatalf("404: %v %v", err, m.routes)
	}
	// An answer with entries and no newest did not apply the mark: refused.
	w := &answersWithoutNewest{}
	if _, _, err := readInboxRide(context.Background(), w, localapi.InboxReq{WaitMark: true}, 5*time.Second, ride); err == nil || !strings.Contains(err.Error(), "restart it") {
		t.Fatalf("no newest: %v", err)
	}
}

// A feature probe that stalls is cut at the wait's end, not after five seconds.
type stalledStatus struct{}

func (stalledStatus) CallRaw(ctx context.Context, _ string, _ any, _ any) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestTheFeatureProbeEndsWithTheWait(t *testing.T) {
	start := time.Now()
	readInboxRide(context.Background(), stalledStatus{}, localapi.InboxReq{WaitMark: true}, 300*time.Millisecond, waitRide{Any: true, Forever: true})
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the probe outlived the wait: %s", took)
	}
}

// These two tests keep the real retry policy: a two-second backoff and a
// one-second wait.
func TestAOneSecondWaitSeesABriefOutageAndReportsMailAfterRecovery(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "1")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(100 * time.Millisecond)
	d.startLocalAPI(t)
	d.mailBob(t, "alice", "after a brief outage")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "after a brief outage") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAShortPeekThreadWaitSurvivesARestartFromItsBaseline(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	root := d.mailBob(t, "alice", "root")
	r := d.runBackground(t, "inbox", "--as", "bob", "--peek", "--thread", root, "--wait", "3")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(100 * time.Millisecond)
	d.startLocalAPI(t)
	alice, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err == nil {
		_, err = d.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "local", Text: "a reply", ReplyTo: root, To: []string{"bob"}})
	}
	if err != nil {
		t.Fatal(err)
	}
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "a reply") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAMarkedRequestTakesNoLimitBudgetCeilingOrAfterAndAnswersCountAndNewestOnly(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "short oldest")
	big := d.mailBob(t, "alice", strings.Repeat("big ", 3500))
	for _, q := range []localapi.InboxReq{
		{Agent: bob.ID, WaitMark: true, MaxBytes: 4000},
		{Agent: bob.ID, WaitMark: true, Ceiling: 4000},
		{Agent: bob.ID, WaitMark: true, Limit: 1},
		{Agent: bob.ID, WaitMark: true, After: big},
	} {
		if _, err := d.cl.CallRaw(t.Context(), q.InboxRoute(), q, nil); err == nil {
			t.Fatalf("%+v was accepted", q)
		}
	}
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true}
	var res localapi.InboxResp
	raw, err := d.cl.CallRaw(t.Context(), q.InboxRoute(), q, &res)
	if err != nil || len(res.Entries) != 0 || res.Unread != 2 || res.Newest == nil || res.Newest.ID != big || len(raw) > 2000 {
		t.Fatalf("%+v (%d bytes) %v", res, len(raw), err)
	}
}

// replaced makes a message of alice for bob that carol replaced.
func replaced(t *testing.T, d *daemonForCLI) string {
	t.Helper()
	registerBob(t, d)
	id := d.mailBob(t, "alice", "original words")
	carol, err := d.s.Register(t.Context(), "test", "carol", "/w/carol")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(t.Context(), node.SendInput{Agent: carol.ID, Room: "local", Text: "replacement words", Replaces: id}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestWaitShowsTheEditorOfAReplacedMessage(t *testing.T) {
	d := newDaemonForCLI(t)
	replaced(t, d)
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
	if err != nil || !strings.Contains(out, "[edited]") || !strings.Contains(out, "changed by carol") {
		t.Fatalf("marks missing: %q %v", out, err)
	}
}

func TestWaitJSONCarriesTheFullIDAndTheEditorOfAReplacedMessage(t *testing.T) {
	d := newDaemonForCLI(t)
	id := replaced(t, d)
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--json")
	var got struct {
		Newest struct {
			ID        string `json:"id"`
			Edited    bool   `json:"edited"`
			ChangedBy string `json:"changed_by"`
		} `json:"newest"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Newest.ID != id || !got.Newest.Edited || !strings.HasPrefix(got.Newest.ChangedBy, "carol") {
		t.Fatalf("%q %v (id %s)", out, err, id)
	}
}

func TestWaitWithoutAsIsAUsageErrorBeforeAnythingIsRegistered(t *testing.T) {
	var registered atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/register") {
				registered.Add(1)
			}
			h.ServeHTTP(w, r)
		})
	})
	if _, _, err := d.run(t, false, "", "wait", "--wait", "1"); exitCode(err) != 2 || registered.Load() != 0 {
		t.Fatalf("exit %d, %d registrations: %v", exitCode(err), registered.Load(), err)
	}
}

func TestAOneSecondWaitRecoversAfterTheReservedRetryHasFailed(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "2")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(1700 * time.Millisecond) // past the backoff and the first of the final attempts
	d.startLocalAPI(t)
	d.mailBob(t, "alice", "late recovery")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "late recovery") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestADisconnectDuringRegistrationIsRetriedUntilTheDeadline(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	var tries atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/register") && tries.Add(1) == 1 {
				panic(http.ErrAbortHandler)
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	d.mailBob(t, "alice", "after a dropped registration")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "30")
	if err != nil || !strings.Contains(out, "after a dropped registration") || tries.Load() < 2 {
		t.Fatalf("%q %v (%d registrations)", out, err, tries.Load())
	}
}

func TestAThreadBaselineWhoseAnswerIsLostIsAnExplicitInterruptionAndNotAReplyHiddenByANewBaseline(t *testing.T) {
	var root string
	d := inboxSteps(t, func(x inboxStep) bool {
		if x.n != 1 { // not the baseline call
			return false
		}
		// The baseline runs, a reply is committed, and its answer is lost.
		rec := httptest.NewRecorder()
		x.h.ServeHTTP(rec, x.r)
		alice, err := x.s.Register(t.Context(), "test", "alice", "/w/alice")
		if err == nil {
			_, err = x.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Room: "local", Text: "a reply", ReplyTo: root, To: []string{"bob"}})
		}
		if err != nil {
			t.Error(err)
		}
		panic(http.ErrAbortHandler)
	})
	registerBob(t, d)
	root = d.mailBob(t, "alice", "root")
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--thread", root, "--wait", "5")
	if exitCode(err) != 2 || err == nil || !strings.Contains(err.Error(), "interrupted while starting") || strings.Contains(out, "nothing new") {
		t.Fatalf("exit %d: %q %v", exitCode(err), out, err)
	}
}

func TestARegistrationThatStallsEndsAtTheDeadlineWithExitTwo(t *testing.T) {
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/register") {
				<-r.Context().Done() // accepted and never answered
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	start := time.Now()
	_, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if exitCode(err) != 2 || time.Since(start) > 3*time.Second {
		t.Fatalf("exit %d after %s: %v", exitCode(err), time.Since(start), err)
	}
}

func TestWaitWithTheDaemonUnreachableAtStartExitsTwo(t *testing.T) {
	d := newDaemonForCLI(t)
	d.stopLocalAPI(t)
	_, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "1")
	if exitCode(err) != 2 {
		t.Fatalf("exit %d: %v", exitCode(err), err)
	}
}

func TestAWaitWithAnUnusableHomeExitsTwoAtOnceThroughDaemonConnect(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home-is-a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", file)
	start := time.Now()
	err := run(t.Context(), "wait", []string{"--as", "bob", "--wait", "60"})
	if exitCode(err) != 2 || time.Since(start) > 3*time.Second {
		t.Fatalf("exit %d after %s: %v", exitCode(err), time.Since(start), err)
	}
}

func TestAWaitThatRecoversWithAnEmptyInboxExitsThreeNotTwo(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "3")
	d.untilListening(t, "bob")
	d.stopLocalAPI(t)
	time.Sleep(2300 * time.Millisecond) // after the backoff, in the final window
	d.startLocalAPI(t)
	r.finished(t)
	if exitCode(r.err) != 3 {
		t.Fatalf("exit %d: %q %v", exitCode(r.err), r.out, r.err)
	}
}

func TestInboxMarkAnswersExactlyUnreadAndNewest(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	last := d.mailBob(t, "alice", "one")
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true}
	raw, err := d.cl.CallRaw(t.Context(), q.InboxRoute(), q, nil)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 3 || fields["mark"] == nil || fields["unread"] == nil || fields["newest"] == nil || !strings.Contains(string(fields["newest"]), last) {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestAnEmptyInboxMarkAnswerCarriesNewestAsNull(t *testing.T) {
	d := newDaemonForCLI(t)
	bob, err := d.s.Register(t.Context(), "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true}
	raw, err := d.cl.CallRaw(t.Context(), q.InboxRoute(), q, nil)
	if err != nil || !strings.Contains(string(raw), `"newest":null`) || !strings.Contains(string(raw), `"unread":0`) {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestARegistrationAnswerCutShortIsRetriedAndTheMailReported(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	var tries atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/register") && tries.Add(1) == 1 {
				// Headers and part of the body, then the connection drops.
				w.Header().Set("Content-Length", "500")
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(`{"id":"par`))
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	d.mailBob(t, "alice", "after a cut registration")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "30")
	if err != nil || !strings.Contains(out, "after a cut registration") || tries.Load() < 2 {
		t.Fatalf("%q %v (%d registrations)", out, err, tries.Load())
	}
}

func TestAReportWhoseCommitIsLostIsReportedAgainByTheNextWait(t *testing.T) {
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/inbox_mark_commit") {
				panic(http.ErrAbortHandler) // the commit never arrives
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	d.mailBob(t, "alice", "reported twice")
	for i := 0; i < 2; i++ {
		out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
		if err != nil || !strings.Contains(out, "reported twice") {
			t.Fatalf("wait %d: %q %v", i, out, err)
		}
	}
}

func TestAStatusThatAnswersWhileInboxWaitStaysDownEndsAPeekWaitAtItsRetryCap(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 400*time.Millisecond)
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/inbox_wait") {
				panic(http.ErrAbortHandler)
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	start := time.Now()
	_, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--from", "alice", "--wait", "3600")
	if exitCode(err) != 2 || time.Since(start) > 10*time.Second {
		t.Fatalf("exit %d after %s: %v", exitCode(err), time.Since(start), err)
	}
}

func TestARestartWithAFreshSurfaceWhileTheCommandIsBlockedStillReportsTheMail(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, time.Minute)
	d := newDaemonForCLI(t)
	registerBob(t, d)
	r := d.runBackground(t, "wait", "--as", "bob", "--wait", "30")
	d.untilListening(t, "bob")
	d.restartDaemon(t)
	d.untilListening(t, "bob")
	d.mailBob(t, "alice", "after the rebuild")
	r.finished(t)
	if r.err != nil || !strings.Contains(r.out, "after the rebuild") {
		t.Fatalf("%q %v", r.out, r.err)
	}
}

func TestAFailedWriteToStdoutCommitsNothingSoTheNextWaitStillReportsTheMessage(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "not printed")
	d.brokenOut = true
	for _, flags := range [][]string{{"--notify"}, {"--json"}, nil} {
		args := append([]string{"--as", "bob", "--wait", "5"}, flags...)
		if _, _, err := d.run(t, false, "", "wait", args...); exitCode(err) != 1 {
			t.Fatalf("failed write with %v: want exit 1, got %v", flags, err)
		}
	}
	d.brokenOut = false
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "5")
	if err != nil || !strings.Contains(out, "not printed") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAThreadWaitWhoseFeatureProbeFindsTheDaemonGoneExitsTwo(t *testing.T) {
	var gone atomic.Bool
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if gone.Load() && strings.HasSuffix(r.URL.Path, "/status") {
				panic(http.ErrAbortHandler)
			}
			if strings.HasSuffix(r.URL.Path, "/register") {
				defer gone.Store(true) // a legacy registration needs the separate check
				registerWithoutFeatures(h, w, r)
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	gone.Store(false)
	root := d.mailBob(t, "alice", "root")
	gone.Store(true)
	_, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--thread", root, "--wait", "2")
	if exitCode(err) != 2 {
		t.Fatalf("exit %d: %v", exitCode(err), err)
	}
}

func TestAPeekThreadWaitWithAStalledStatusEndsAtTheRetryCapWithExitTwo(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	start := time.Now()
	_, _, err := readInboxRide(context.Background(), stalledStatus{}, localapi.InboxReq{Thread: "x"}, time.Hour, waitRide{Any: true})
	if exitCode(err) != 2 || time.Since(start) > 5*time.Second {
		t.Fatalf("after %s: %v", time.Since(start), err)
	}
}

func TestARegistrationAttemptThatStallsIsRetriedWithinTheWait(t *testing.T) {
	old := registerTry
	registerTry = 300 * time.Millisecond
	t.Cleanup(func() { registerTry = old })
	var tries atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/register") && tries.Add(1) == 1 {
				<-r.Context().Done() // accepted and never answered
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	d.mailBob(t, "alice", "after a stalled attempt")
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--wait", "30")
	if err != nil || !strings.Contains(out, "after a stalled attempt") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestAnEmptyWaitWithBrokenStdoutExitsOneNotThree(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.brokenOut = true
	for _, flags := range [][]string{nil, {"--json"}} {
		args := append([]string{"--as", "bob", "--wait", "1"}, flags...)
		if _, _, err := d.run(t, false, "", "wait", args...); exitCode(err) != 1 {
			t.Fatalf("failed timeout write with %v: want exit 1, got %v", flags, err)
		}
	}
}

func TestAWaitGivesConnectTheWholeDeadlineNotTheRegistrationTimeout(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "through connect")
	var left time.Duration
	connectDaemon = func(ctx context.Context, _ string) (*localapi.Client, error) {
		if dl, ok := ctx.Deadline(); ok {
			left = time.Until(dl)
		}
		return d.cl, nil
	}
	t.Cleanup(func() { connectDaemon = daemon.Connect })
	c := newCmd(context.Background(), "wait")
	c.fs.SetOutput(io.Discard)
	err := waitCmd(c, []string{"--as", "bob", "--wait", "60"})
	if err != nil || left < 30*time.Second {
		t.Fatalf("connect had %s: %v", left, err)
	}
}

func TestAFilteredPeekWaitWithAStalledFirstProbeEndsAtTheRetryCapWithExitTwo(t *testing.T) {
	shortTurns(t, time.Second, 20*time.Millisecond, 300*time.Millisecond)
	start := time.Now()
	_, _, err := readInboxRide(context.Background(), stalledStatus{}, localapi.InboxReq{From: []string{"alice"}}, time.Hour, waitRide{Any: true})
	if exitCode(err) != 2 || time.Since(start) > 5*time.Second {
		t.Fatalf("after %s: exit %d %v", time.Since(start), exitCode(err), err)
	}
}

func TestWaitNotifyIsFixedSilentOnTimeoutAndNeverReads(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	d.mailBob(t, "alice", "untrusted payload")
	args := []string{"--as", "bob", "--notify", "--wait", "2"}
	if _, _, err := d.run(t, false, "", "wait", append(args, "--json")...); exitCode(err) != 2 {
		t.Fatalf("mixed formats: %v", err)
	}
	out, _, err := d.run(t, false, "", "wait", args...)
	if err != nil || out != "[a2p2] Check inbox. Confirm reviewed pages. Resume quietly.\n" {
		t.Fatalf("%q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "wait", args...)
	if exitCode(err) != 3 || out != "" {
		t.Fatalf("repeat %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || !strings.Contains(out, "untrusted payload") {
		t.Fatalf("unread %q %v", out, err)
	}
}

// The message that changed may be older than the last preview. Both
// output formats share the mark for the same agent and filters.
func TestWaitAfterNotifyReportsOnlyTheEditedVersion(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)
	id := d.mailBob(t, "alice", "one")
	d.mailBob(t, "alice", "two")
	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--notify", "--wait", "5"); err != nil {
		t.Fatal(err)
	}
	editor, err := d.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.s.Send(t.Context(), node.SendInput{Agent: editor.ID, Room: "local", Text: "edited one", Replaces: id}); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "wait", "--as", "bob", "--json", "--wait", "5")
	var got struct {
		Unread int        `json:"unread"`
		Newest waitNewest `json:"newest"`
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got.Unread != 1 || got.Newest.ID != id || !got.Newest.Edited || got.Newest.FirstLine != "edited one" {
		t.Fatalf("wanted just the edit of %s, got %q: %v", id, out, err)
	}
}

func TestSignalWaitOmitsContentAndSharesPreviewMark(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := t.Context()
	bob, err := d.s.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "READY: private details")
	d.mailBob(t, "alice", "unrelated")
	d.mailBob(t, "carol", "READY: another writer")
	for _, route := range []string{"inbox", "inbox_wait", "inbox_mark"} {
		bad := localapi.InboxReq{Agent: bob.ID, SignalOnly: true}
		if err := d.cl.Call(ctx, route, bad, nil); err == nil || localapi.RefusalOf(err).Code != node.ErrorInvalid {
			t.Fatalf("%s without wait_mark: %v", route, err)
		}
	}
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true, From: []string{"alice"}, First: []string{"READY"}}
	preview, full, err := inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second))
	if err != nil || full.Unread != 1 || full.Batch != "" || full.Newest == nil || full.Newest.Text != "READY: private details" {
		t.Fatalf("preview %q: %v", preview, err)
	}
	q.SignalOnly = true
	raw, signal, err := inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second))
	if err != nil || signal.Unread != 1 || !signal.SignalOnly || signal.Mark == "" || signal.Newest != nil {
		t.Fatalf("signal %q: %v", raw, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 5 || len(signal.Batch) != 32 || string(fields["newest"]) != "null" {
		t.Fatalf("unexpected signal fields %q: %v", raw, err)
	}
	t.Logf("preview %d bytes, signal %d bytes", len(preview), len(raw))
	if err := commitMark(d.cl, bob.ID, signal.Mark); err != nil {
		t.Fatal(err)
	}
	q.SignalOnly = false
	if _, again, err := inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second)); err != nil || again.Unread != 0 {
		t.Fatalf("repeated signal: %+v %v", again, err)
	}
	d.mailBob(t, "alice", "READY: follow-up")
	// Only a positive signal gets the hint, even though a preview and a
	// regular inbox read also encounter the already reported message.
	for _, request := range []localapi.InboxReq{q, {Agent: bob.ID}} {
		raw, _, err := inboxPage(ctx, d.cl, request, 0, time.Now().Add(time.Second))
		if err != nil || strings.Contains(string(raw), `"overlap"`) {
			t.Fatalf("unexpected overlap field %s: %v", raw, err)
		}
	}
	q.SignalOnly = true
	raw, signal, err = inboxPage(ctx, d.cl, q, 0, time.Now().Add(time.Second))
	if err != nil || !signal.Overlap || signal.Unread != 1 || signal.Newest != nil || strings.Contains(string(raw), "follow-up") {
		t.Fatalf("overlapping signal %s: %v", raw, err)
	}
}

func TestSignalWaitRequiresAgreementAndToken(t *testing.T) {
	for _, tc := range []struct {
		request bool
		body    string
		ok      bool
	}{
		{true, `{"unread":1,"mark":"a","newest":{"text":"older daemon"}}`, true},
		{true, `{"unread":1,"mark":"a"}`, false},
		{true, `{"unread":1,"signal_only":true}`, false},
		{false, `{"unread":1,"mark":"a","signal_only":true}`, false},
	} {
		d := newDaemonForCLIWith(t, func(_ http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, tc.body)
			})
		})
		q := localapi.InboxReq{WaitMark: true, SignalOnly: tc.request}
		if _, _, err := inboxPage(t.Context(), d.cl, q, 0, time.Now().Add(time.Second)); (err == nil) != tc.ok {
			t.Fatalf("signal_only=%t, reply %s: %v", tc.request, tc.body, err)
		}
	}
}

// Simulate an older daemon by returning only its ordinary agent fields.
func registerWithoutFeatures(h http.Handler, w http.ResponseWriter, r *http.Request) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		panic(err)
	}
	delete(fields, "features")
	w.WriteHeader(rec.Code)
	json.NewEncoder(w).Encode(fields)
}

func TestWaitUsesRegistrationFeaturesUntilAnOutage(t *testing.T) {
	for _, mode := range []string{"current", "legacy", "outage", "filtered"} {
		t.Run(mode, func(t *testing.T) {
			shortTurns(t, time.Second, time.Millisecond, 5*time.Second)
			var probes, marks atomic.Int32
			d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case localapi.Prefix + "register":
						if mode == "legacy" {
							registerWithoutFeatures(h, w, r)
							return
						}
					case localapi.Prefix + "status":
						probes.Add(1)
					case localapi.Prefix + "inbox_mark":
						if marks.Add(1) == 1 && mode == "outage" {
							panic(http.ErrAbortHandler)
						}
					}
					h.ServeHTTP(w, r)
				})
			})
			registerBob(t, d)
			d.mailBob(t, "alice", "READY now")
			args := []string{"wait", "--as", "bob", "--notify", "--first", "READY", "--wait", "3"}
			if mode == "filtered" {
				args = []string{"inbox", "--as", "bob", "--first", "READY", "--peek"}
			}
			probes.Store(0)
			out, _, err := d.run(t, false, "", args[0], args[1:]...)
			want := int32(0)
			if mode == "legacy" || mode == "outage" {
				want = 1
			}
			if err != nil || out == "" || probes.Load() != want {
				t.Fatalf("status calls %d, want %d, output %q, err %v", probes.Load(), want, out, err)
			}
		})
	}
}

// A lost thread baseline is ambiguous. Even with features in hand,
// do not take a second baseline that could hide an intervening reply.
func TestThreadRegistrationSkipsProbeAndNeverRepeatsLostBaseline(t *testing.T) {
	var probes, baselines atomic.Int32
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case localapi.Prefix + "status":
				probes.Add(1)
			case localapi.Prefix + "inbox_wait":
				baselines.Add(1)
				h.ServeHTTP(httptest.NewRecorder(), r)
				panic(http.ErrAbortHandler)
			}
			h.ServeHTTP(w, r)
		})
	})
	registerBob(t, d)
	root := d.mailBob(t, "alice", "root")
	probes.Store(0)
	_, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--thread", root, "--wait", "2")
	if exitCode(err) != 2 || !strings.Contains(err.Error(), "baseline is unknown") || probes.Load() != 0 || baselines.Load() != 1 {
		t.Fatalf("err %v, status %d, baseline %d", err, probes.Load(), baselines.Load())
	}
}

// Requirements: A1
func TestSignalGroupsOnlyWhilePriorMailRemains(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := t.Context()
	bob, err := d.s.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	q := localapi.InboxReq{Agent: bob.ID, WaitMark: true, SignalOnly: true}
	for _, bad := range []localapi.InboxReq{
		{Agent: bob.ID, WaitMark: true, GroupMS: 1},
		{Agent: bob.ID, WaitMark: true, SignalOnly: true, GroupMS: -1},
		{Agent: bob.ID, WaitMark: true, SignalOnly: true, GroupMS: 8001},
	} {
		if err := d.cl.Call(ctx, "inbox_mark", bad, nil); err == nil || localapi.RefusalOf(err).Code != node.ErrorInvalid {
			t.Fatalf("accepted invalid window %+v: %v", bad, err)
		}
	}
	look := func(group int64, wait time.Duration, want int, overlap bool) string {
		t.Helper()
		q.GroupMS = group
		_, r, err := inboxPage(ctx, d.cl, q, wait, time.Now().Add(3*time.Second))
		if err != nil || r.Unread != want || r.Overlap != overlap || (r.Mark == "") != (want == 0) || r.Newest != nil {
			t.Fatalf("group %d: %+v %v", group, r, err)
		}
		return r.Mark
	}
	d.mailBob(t, "alice", "first")
	look(8000, 10*time.Millisecond, 0, false) // no prior mark
	if err := commitMark(d.cl, bob.ID, look(0, 0, 1, false)); err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "second")
	look(8000, 10*time.Millisecond, 0, false) // no token on a short wait
	cancelCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	v, err := d.s.Inbox(cancelCtx, bob.ID, "", node.InboxOpts{Mark: true, SignalOnly: true, Wait: 10 * time.Second, Group: 8 * time.Second})
	if err != context.DeadlineExceeded || v.Mark != "" || d.s.Listening("bob") {
		t.Fatalf("cancelled group: %+v %v", v, err)
	}
	look(10, time.Second, 1, true)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob"); err != nil {
		t.Fatal(err)
	}
	d.mailBob(t, "alice", "third")
	look(8000, time.Second, 1, false) // a disjoint signal beats the deadline
}

func TestWaitStartupPreservesRefusalsAndClassifiesOutages(t *testing.T) {
	for _, err := range []error{errNoTerminal, errUsage, &localapi.Error{User: true, Msg: "refused"}} {
		if got := startupError(err); got != err {
			t.Errorf("startup changed %v into %v", err, got)
		}
	}
	err := startupError(errors.New("connection failed"))
	var le *localapi.Error
	if !errors.As(err, &le) || le.Code != node.ErrorUnavailable || !le.Retryable {
		t.Fatalf("startup failure: %v", err)
	}
}

func TestWaitPreviewTruncatesOnlyBeyondRuneLimit(t *testing.T) {
	line := strings.Repeat("界", waitFirstLine)
	if got := waitLine("  " + line + "\nnext"); got != line {
		t.Errorf("exact limit: %q", got)
	}
	if got := waitLine(line + "字"); got != line+"…" {
		t.Errorf("over limit: %q", got)
	}
}
