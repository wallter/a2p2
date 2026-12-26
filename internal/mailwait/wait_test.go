package mailwait

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

// fake is the local API of a daemon that has mail once unread is set.
type fake struct {
	t        *testing.T
	home     string
	unread   atomic.Bool
	refuse   atomic.Bool
	calls    atomic.Int32
	again    atomic.Bool // of the last wait: another call follows
	reported chan localapi.ReportedReq
}

func newFake(t *testing.T) (*fake, *Wait) {
	t.Helper()
	f := &fake{t: t, home: surfacetest.TempDir(t, "a2p2"), reported: make(chan localapi.ReportedReq, 1)}
	noStart := func(context.Context, string) (*localapi.Client, error) {
		t.Error("it started a daemon")
		return nil, errors.New("not here")
	}
	return f, &Wait{Client: daemon.Client(f.home), Home: f.home, Start: noStart,
		Pace: Pace{Turn: 10 * time.Millisecond, Retry: time.Millisecond, RetryCap: 5 * time.Millisecond},
		Req:  localapi.MailReq{Session: "s", InboxReq: localapi.InboxReq{Agent: "bob@1", Listen: &localapi.ListenReq{Kind: node.ListenWait}}}}
}

// up runs the daemon until the function that it returns stops it.
func (f *fake) up() (stop func()) {
	f.t.Helper()
	ln, err := net.Listen("unix", daemon.SockPath(f.home))
	if err != nil {
		f.t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(localapi.Prefix+"wait", func(w http.ResponseWriter, r *http.Request) {
		var q localapi.MailReq
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			f.t.Error(err)
		}
		f.calls.Add(1)
		f.again.Store(q.Listen.Again)
		if f.refuse.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"another wait is open","code":"not_allowed"}`))
			return
		}
		var res localapi.MailResp
		if f.unread.Load() {
			res.Unread = 1
		} else {
			time.Sleep(time.Duration(q.WaitMS) * time.Millisecond)
		}
		_ = json.NewEncoder(w).Encode(res)
	})
	mux.HandleFunc(localapi.Prefix+"reported", func(w http.ResponseWriter, r *http.Request) {
		var q localapi.ReportedReq
		_ = json.NewDecoder(r.Body).Decode(&q)
		f.reported <- q
		_, _ = w.Write([]byte("{}"))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	stop = func() { srv.Close() }
	f.t.Cleanup(stop)
	return stop
}

func TestAWaitAsksAgainUntilThereIsMailAndReportsItForItsAgent(t *testing.T) {
	t.Parallel()
	f, w := newFake(t)
	f.up()
	go func() {
		for f.calls.Load() < 3 {
			time.Sleep(time.Millisecond)
		}
		f.unread.Store(true)
	}()
	res, raw, err := w.Next(t.Context())
	if err != nil || res.Unread != 1 || len(raw) == 0 || w.Calls < 3 || !f.again.Load() {
		t.Fatalf("%+v after %d calls, which said that another follows: %v: %v", res, w.Calls, f.again.Load(), err)
	}
	if err := w.Report(localapi.ReportedReq{Signal: true}); err != nil {
		t.Fatal(err)
	}
	if q := <-f.reported; q.Agent != "bob@1" || q.Session != "s" || !q.Signal {
		t.Fatalf("%+v", q)
	}
}

func TestAWaitEndsWhenItsTimeIsUpAndSaysIfTheDaemonIsAway(t *testing.T) {
	t.Parallel()
	f, w := newFake(t)
	stop := f.up()
	w.Pace.Turn = time.Minute // one call, and so the last one
	w.Until = time.Now().Add(50 * time.Millisecond)
	if _, _, err := w.Next(t.Context()); !errors.Is(err, ErrRanOut) || f.again.Load() {
		t.Fatalf("%v, the last call says that another follows: %v", err, f.again.Load())
	}
	stop()
	w.Until = time.Now().Add(20 * time.Millisecond)
	if _, _, err := w.Next(t.Context()); !errors.Is(err, ErrDaemonGone) || !Away(err) {
		t.Fatal(err)
	}
}

func TestAWaitStartsOnlyADaemonThatCrashed(t *testing.T) {
	t.Parallel()
	f, w := newFake(t)
	f.unread.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := w.Next(ctx); !errors.Is(err, context.DeadlineExceeded) { // no socket: it was stopped
		t.Fatal(err)
	}
	sock := daemon.SockPath(f.home)
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // as a killed daemon leaves it
		t.Fatal(err)
	}
	starts := 0
	w.Start = func(_ context.Context, home string) (*localapi.Client, error) {
		starts++
		if home != f.home {
			t.Errorf("started for %q", home)
		}
		_ = os.Remove(sock)
		f.up()
		return nil, nil
	}
	if res, _, err := w.Next(t.Context()); err != nil || res.Unread != 1 || starts != 1 {
		t.Fatalf("%+v %v after %d starts", res, err, starts)
	}
}

func TestAWaitPassesOnARefusal(t *testing.T) {
	t.Parallel()
	f, w := newFake(t)
	f.refuse.Store(true)
	f.up()
	if _, _, err := w.Next(t.Context()); err == nil || Away(err) || localapi.RefusalOf(err).Code != node.ErrorNotAllowed || w.Calls != 1 {
		t.Fatalf("%v after %d calls", err, w.Calls)
	}
}
