package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/remote"
)

// ccomp is a computer with Remote Control. It listens if addr is set.
type ccomp struct {
	countH
	t      *testing.T
	id     *Identity
	book   *addrbook.Book
	ctl    *Control
	addr   string
	member atomic.Bool
	serve  atomic.Pointer[remote.Serve]
	stop   func()
}

func (c *ccomp) Control() *Control      { return c.ctl }
func (c *ccomp) SharesRoom(string) bool { return c.member.Load() }
func (c *ccomp) node() string           { return c.id.NodeID() }

// echo answers with who asked and what.
func echo(_ context.Context, from string, q remote.Request) remote.Reply {
	b, _ := json.Marshal(from + " " + q.Op + " " + string(q.Args))
	return remote.Reply{Result: b}
}

func newCComp(t *testing.T, listen bool, change func(*controlLimits)) *ccomp {
	t.Helper()
	c := &ccomp{t: t, id: newID(t), book: addrbook.NewBook()}
	c.member.Store(true)
	c.answerWith(echo)
	c.open(change)
	t.Cleanup(func() { c.ctl.Close() })
	if listen {
		c.listen("127.0.0.1:0")
	}
	return c
}

func (c *ccomp) open(change func(*controlLimits)) {
	lm := defaultControlLimits()
	if change != nil {
		change(&lm)
	}
	c.ctl = newControl(c.id, c.book, ControlOpts{Member: c.SharesRoom, Serve: func(ctx context.Context, from string, q remote.Request) remote.Reply {
		return (*c.serve.Load())(ctx, from, q)
	}}, lm)
}

func (c *ccomp) answerWith(f remote.Serve) { c.serve.Store(&f) }

func (c *ccomp) listen(addr string) {
	c.t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		c.t.Fatal(err)
	}
	c.addr = ln.Addr().String()
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, c.id, c) }()
	var once sync.Once
	c.stop = func() {
		once.Do(func() {
			cancel()
			c.ctl.Close()
			if err := <-done; err != nil {
				c.t.Errorf("Serve: %v", err)
			}
		})
	}
	c.t.Cleanup(c.stop)
}

func (c *ccomp) knows(node, addr string) { c.book.Learn(node, []string{addr}, time.Now()) }

// hold keeps a link of c open to the computer at addr, as the daemon does.
func (c *ccomp) hold(to *ccomp, addr string) (stop func()) {
	c.knows(to.node(), addr)
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() {
		defer close(done)
		remote.Keeper{Granted: func() []string { return []string{to.node()} }, Hold: c.ctl.Hold}.Run(ctx)
	}()
	stop = func() { cancel(); <-done }
	c.t.Cleanup(stop)
	return stop
}

func waitFor(t *testing.T, d time.Duration, what string, cond func() bool) time.Duration {
	t.Helper()
	began := time.Now()
	for !cond() {
		if time.Since(began) > d {
			t.Fatalf("not within %s: %s", d, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return time.Since(began)
}

func (c *ccomp) linked(to *ccomp) func() bool {
	return func() bool { return c.ctl.linkTo(to.node()) != nil }
}

func ask(t *testing.T, from, to *ccomp, args string) string {
	t.Helper()
	r, err := from.ctl.Call(bg, to.node(), remote.Request{Op: "say", Args: json.RawMessage(args)})
	var s string
	if err != nil || r.Code != "" || json.Unmarshal(r.Result, &s) != nil {
		t.Fatalf("call: %+v, %v", r, err)
	}
	return s
}

func TestControlReachesAComputerThatCanBeDialledAndSaysWhoAsksByTheProvenKey(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, false, nil), newCComp(t, true, nil)
	a.knows(b.node(), b.addr)
	if got := ask(t, a, b, `{"from":"someone else"}`); got != a.node()+` say {"from":"someone else"}` {
		t.Fatal(got)
	}
}

func TestControlReachesAComputerThatOnlyConnectsOutOverTheLinkItHolds(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, nil), newCComp(t, false, nil)
	if _, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("before the link: %v", err)
	}
	stop := b.hold(a, a.addr)
	waitFor(t, 10*time.Second, "a link", a.linked(b))
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			n := fmt.Sprint(i)
			for {
				r, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say", Args: json.RawMessage(n)})
				if errors.Is(err, remote.ErrBusy) {
					time.Sleep(200 * time.Millisecond) // its rate is limited too
					continue
				}
				if want := `"` + a.node() + ` say ` + n + `"`; err != nil || string(r.Result) != want {
					t.Errorf("%s: %+v %v", n, r, err)
				}
				return
			}
		})
	}
	wg.Wait()
	stop()
	waitFor(t, 2*time.Second, "the end of the link", func() bool { return !a.linked(b)() })
	if _, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("after the grant ended: %v", err)
	}
}

func TestControlTellsAnOlderA2P2FromAnUnreachableOne(t *testing.T) {
	t.Parallel()
	old := &ccomp{t: t, id: newID(t), book: addrbook.NewBook()} // it has no Control, so no route
	old.member.Store(true)
	old.addr = serve(t, old.id, old, nil)
	a := newCComp(t, false, nil)
	a.knows(old.node(), old.addr)
	if _, err := a.ctl.Call(bg, old.node(), remote.Request{Op: "say"}); !errors.Is(err, remote.ErrTooOld) {
		t.Fatalf("a call: %v", err)
	}
	if err := a.ctl.Hold(bg, old.node()); !errors.Is(err, remote.ErrTooOld) {
		t.Fatalf("a link: %v", err)
	}
}

func TestControlTakesNothingFromAComputerThatSharesNoRoom(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, nil), newCComp(t, true, nil)
	a.knows(b.node(), b.addr)
	b.answerWith(func(context.Context, string, remote.Request) remote.Reply {
		t.Error("served")
		return remote.Reply{}
	})
	b.member.Store(false)
	if r, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); err != nil || r.Code != "not_allowed" {
		t.Fatalf("a call: %+v %v", r, err)
	}
	if err := a.ctl.Hold(bg, b.node()); err == nil || errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("a link: %v", err)
	}
	// Over a link that was open when the last shared room was left.
	b.member.Store(true)
	b.hold(a, a.addr)
	waitFor(t, 10*time.Second, "a link", a.linked(b))
	b.member.Store(false)
	if r, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); err != nil || r.Code != "not_allowed" {
		t.Fatalf("a call over the link: %+v %v", r, err)
	}
	a.member.Store(false)
	if _, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); !errors.Is(err, remote.ErrUnreachable) || a.linked(b)() {
		t.Fatalf("a call to a computer that left: %v", err)
	}
}

func TestControlBoundsSizesAndAnswersWhatItCannotRead(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, false, nil), newCComp(t, true, nil)
	a.knows(b.node(), b.addr)
	big := strings.Repeat("x", remote.MaxReply)
	b.answerWith(func(context.Context, string, remote.Request) remote.Reply {
		return remote.Reply{Result: json.RawMessage(`"` + big + `"`)}
	})
	for _, q := range []remote.Request{{Op: "big reply"}, {Op: "big request", Args: json.RawMessage(`"` + big[:remote.MaxRequest] + `"`)}} {
		if r, err := a.ctl.Call(bg, b.node(), q); err != nil || r.Code != "too_big" || r.Result != nil {
			t.Fatalf("%s: %+v %v", q.Op, r, err)
		}
	}
	if r, err := a.ctl.Call(bg, b.node(), remote.Request{}); err != nil || r.Code != "bad_request" {
		t.Fatalf("no operation: %+v %v", r, err)
	}
}

func TestOneComputerCannotTakeTheRemoteControlOfAnother(t *testing.T) {
	t.Parallel()
	greedy, other := newCComp(t, false, func(l *controlLimits) { l.asked = 30 }), newCComp(t, false, nil)
	b := newCComp(t, true, nil)
	greedy.knows(b.node(), b.addr)
	other.knows(b.node(), b.addr)
	goOn, busy := make(chan struct{}), atomic.Int64{}
	b.answerWith(func(ctx context.Context, from string, q remote.Request) remote.Reply {
		if from == greedy.node() {
			<-goOn
		}
		return echo(ctx, from, q)
	})
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if _, err := greedy.ctl.Call(bg, b.node(), remote.Request{Op: "say"}); errors.Is(err, remote.ErrBusy) {
				busy.Add(1)
			}
		})
	}
	waitFor(t, 10*time.Second, "refusals", func() bool { return busy.Load() == 22 })
	ask(t, other, b, `1`)
	close(goOn)
	wg.Wait()
}

func TestABigReplyDoesNotHoldUpASmallOne(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, nil), newCComp(t, false, nil)
	p := newProxy(t, a.addr)
	p.rate.Store(1 << 20) // 1 MB/s: the big replies below take 3 s
	big := json.RawMessage(`"` + strings.Repeat("x", remote.MaxReply-100) + `"`)
	b.answerWith(func(ctx context.Context, from string, q remote.Request) remote.Reply {
		if q.Op == "big" {
			return remote.Reply{Result: big}
		}
		return echo(ctx, from, q)
	})
	b.hold(a, p.addr)
	waitFor(t, 10*time.Second, "a link", a.linked(b))
	began := time.Now()
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if r, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "big"}); err != nil || len(r.Result) != len(big) {
				t.Errorf("big: %d bytes, %q, %v", len(r.Result), r.Code, err)
			}
		})
	}
	time.Sleep(300 * time.Millisecond)
	var worst time.Duration
	for range 10 {
		at := time.Now()
		ask(t, a, b, `1`)
		worst = max(worst, time.Since(at))
	}
	wg.Wait()
	all := time.Since(began)
	t.Logf("small replies: at most %s, while three big ones took %s", worst, all)
	if worst > all/3 {
		t.Fatalf("a small reply took %s of the %s", worst, all)
	}
}

// Only a computer that began to answer is slow. One that never does is not reached, though the same limit ends the call.
func TestASlowAnswerIsNotAComputerThatIsOff(t *testing.T) {
	a, b := newCComp(t, false, nil), newCComp(t, true, nil)
	a.knows(b.node(), b.addr)
	ask(t, a, b, `{}`)
	b.answerWith(func(ctx context.Context, _ string, _ remote.Request) remote.Reply {
		<-ctx.Done()
		return remote.Reply{}
	})
	call := func(to string) error {
		ctx, cancel := context.WithTimeout(bg, 500*time.Millisecond)
		defer cancel()
		_, err := a.ctl.Call(ctx, to, remote.Request{Op: "say"})
		return err
	}
	if err := call(b.node()); !errors.Is(err, remote.ErrSlow) {
		t.Errorf("a slow answer: %v", err)
	}
	mute, err := net.Listen("tcp", "127.0.0.1:0") // it takes connections and says nothing
	if err != nil {
		t.Fatal(err)
	}
	defer mute.Close()
	off := newID(t).NodeID()
	a.knows(off, mute.Addr().String())
	if err := call(off); !errors.Is(err, remote.ErrUnreachable) || errors.Is(err, remote.ErrSlow) {
		t.Errorf("no answer: %v", err)
	}
}
