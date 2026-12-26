package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func quick(l *controlLimits) {
	l.header, l.call, l.serve = 2*time.Second, 5*time.Second, 2*time.Second
	l.ping, l.pingBack, l.pingReply = 300*time.Millisecond, 500*time.Millisecond, 300*time.Millisecond
	l.rate, l.burst = 1000, 1000
}

// Each call ends in time with its own reply or an error, and a write that is
// repeated under its key until it is answered is done once.
func TestCallsOverAFaultyLineEndOnceAndWritesAreDoneOnce(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"direct", "link"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			a, b := newCComp(t, true, quick), newCComp(t, true, quick)
			var mu sync.Mutex
			done, asked := map[string]int{}, 0
			b.answerWith(func(ctx context.Context, from string, q remote.Request) remote.Reply {
				mu.Lock()
				defer mu.Unlock()
				asked++
				if done[q.Key] == 0 { // what the permissions' side does with a key
					done[q.Key]++
				}
				return echo(ctx, from, q)
			})
			var p *proxy
			if way == "direct" {
				p = newProxy(t, b.addr)
				a.knows(b.node(), p.addr)
			} else {
				p = newProxy(t, a.addr)
				b.hold(a, p.addr)
				surfacetest.Eventually(t, 10*time.Second, "a link", a.linked(b))
			}
			p.faults.Store(40)
			var failed, ok atomic.Int64
			var wg sync.WaitGroup
			for w := range 4 {
				wg.Go(func() {
					for i := range 15 {
						key := fmt.Sprintf("%d-%d", w, i)
						for try := 0; ; try++ {
							began := time.Now()
							r, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "write", Args: json.RawMessage(`"` + key + `"`), Key: key})
							if took := time.Since(began); took > 6*time.Second {
								t.Errorf("a call took %s", took)
							}
							if err == nil {
								var s string
								if json.Unmarshal(r.Result, &s); s != a.node()+` write "`+key+`"` {
									t.Errorf("%s: %+v", key, r)
								}
								ok.Add(1)
								break
							}
							if !errors.Is(err, remote.ErrUnreachable) && !errors.Is(err, remote.ErrBusy) {
								t.Errorf("%s: %v", key, err)
							}
							failed.Add(1)
							if try == 20 {
								p.faults.Store(0)
							}
							time.Sleep(100 * time.Millisecond)
						}
					}
				})
			}
			wg.Wait()
			mu.Lock()
			defer mu.Unlock()
			t.Logf("%d answered, %d failed calls, served %d times, %d connections", ok.Load(), failed.Load(), asked, p.dials.Load())
			if ok.Load() != 60 || len(done) != 60 {
				t.Fatalf("%d answered, %d written", ok.Load(), len(done))
			}
		})
	}
}

func TestALinkComesBackWithinSecondsAfterACutARestartOrSilence(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, quick), newCComp(t, false, quick)
	p := newProxy(t, a.addr)
	b.hold(a, p.addr)
	surfacetest.Eventually(t, 10*time.Second, "a link", a.linked(b))
	again := func(what string) {
		t.Helper()
		took := surfacetest.Eventually(t, 15*time.Second, "a link after "+what, func() bool {
			_, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "say"})
			return err == nil
		})
		t.Logf("after %s: %s", what, took.Round(time.Millisecond))
	}

	started := make(chan struct{}, 1)
	b.answerWith(func(ctx context.Context, from string, q remote.Request) remote.Reply {
		if q.Op == "slow" {
			started <- struct{}{}
			<-ctx.Done()
		}
		return echo(ctx, from, q)
	})
	inFlight := func(during func()) {
		t.Helper()
		got := make(chan error, 1)
		go func() {
			_, err := a.ctl.Call(bg, b.node(), remote.Request{Op: "slow"})
			got <- err
		}()
		<-started
		during()
		select {
		case err := <-got:
			if !errors.Is(err, remote.ErrUnreachable) {
				t.Fatalf("the call in flight: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("the call in flight did not end")
		}
	}
	inFlight(p.cut)
	again("a cut")

	inFlight(func() {
		a.stop()
		a.open(quick)
		t.Cleanup(a.ctl.Close)
		a.listen("127.0.0.1:0")
		p.target.Store(a.addr)
	})
	again("a restart of the caller")

	// Asleep, or a line that swallows everything: nobody is told that the connection ended.
	inFlight(func() { p.silent.Store(true) })
	surfacetest.Eventually(t, 5*time.Second, "that the silent link is given up", func() bool { return !a.linked(b)() })
	p.silent.Store(false)
	again("silence")
}

func TestAnIdleLinkOutlivesTheTimeLimitsOfItsRequests(t *testing.T) {
	t.Parallel()
	lm := func(l *controlLimits) {
		l.header, l.call = 400*time.Millisecond, 500*time.Millisecond
		l.ping, l.pingBack = 200*time.Millisecond, 300*time.Millisecond
	}
	a, b := newCComp(t, true, lm), newCComp(t, false, lm)
	p := newProxy(t, a.addr)
	b.hold(a, p.addr)
	surfacetest.Eventually(t, 10*time.Second, "a link", a.linked(b))
	for range 3 {
		ask(t, a, b, `1`)
		time.Sleep(1500 * time.Millisecond)
	}
	if n := p.dials.Load(); n != 1 {
		t.Fatalf("%d connections, not one", n)
	}
}

func TestANewLinkReplacesTheOldOneAndTheOldOnesEndDoesNotTouchIt(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, nil), newCComp(t, false, nil)
	b.knows(a.node(), a.addr)
	ctx, cancel := context.WithCancel(bg)
	ended := make(chan error, 2)
	go func() { ended <- b.ctl.Hold(ctx, a.node()) }()
	surfacetest.Eventually(t, 10*time.Second, "a link", a.linked(b))
	first := a.ctl.linkTo(b.node())
	go func() { ended <- b.ctl.Hold(ctx, a.node()) }()
	surfacetest.Eventually(t, 10*time.Second, "the second link", func() bool { l := a.ctl.linkTo(b.node()); return l != nil && l != first })
	if err := <-ended; !errors.Is(err, remote.ErrUnreachable) {
		t.Fatal(err)
	}
	first.close()
	ask(t, a, b, `1`)
	cancel()
	<-ended
}

func TestAnIdleLinkCostsOnlyAPingNowAndThen(t *testing.T) {
	t.Parallel()
	a, b := newCComp(t, true, func(l *controlLimits) { l.ping, l.pingBack = 100*time.Millisecond, time.Second }), newCComp(t, false, nil)
	p := newProxy(t, a.addr)
	b.hold(a, p.addr)
	surfacetest.Eventually(t, 10*time.Second, "a link", a.linked(b))
	time.Sleep(200 * time.Millisecond)
	before := p.bytes.Load()
	time.Sleep(2 * time.Second) // at most 20 pings
	if n := p.bytes.Load() - before; n == 0 || n > 20*100 {
		t.Fatalf("%d bytes for 20 pings and their answers", n)
	}
}

func TestLinksOfferedAtTheSameTimeKeepToTheLimit(t *testing.T) {
	t.Parallel()
	const places, offers = 2, 8
	a := newCComp(t, true, func(l *controlLimits) { l.links = places })
	refused := make(chan error, offers)
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	var all []*ccomp
	for range offers {
		c := newCComp(t, false, nil)
		c.knows(a.node(), a.addr)
		all = append(all, c)
	}
	start := make(chan struct{})
	for _, c := range all {
		go func() {
			<-start
			refused <- c.ctl.Hold(ctx, a.node())
		}()
	}
	close(start)
	for range offers - places {
		select {
		case <-refused:
		case <-time.After(10 * time.Second):
			t.Fatalf("more than %d links were taken", places)
		}
	}
	held := func() (n int) {
		for _, c := range all {
			if a.linked(c)() {
				n++
			}
		}
		return n
	}
	surfacetest.Eventually(t, 5*time.Second, "the links that fit", func() bool { return held() == places })
	cancel()
	surfacetest.Eventually(t, 5*time.Second, "their end", func() bool { return held() == 0 })
	// Every place is free again, also those of the offers that were refused.
	for _, c := range all[:places] {
		c.hold(a, a.addr)
	}
	surfacetest.Eventually(t, 5*time.Second, "new links", func() bool { return held() == places })
}

func TestAnOfferTakesAPlaceBeforeItsLinkIsThere(t *testing.T) {
	t.Parallel()
	c := newCComp(t, false, func(l *controlLimits) { l.links = 1 }).ctl
	first, ok := c.admit("a")
	again, same := c.admit("a")
	if _, other := c.admit("b"); !ok || !same || other {
		t.Fatalf("a %v, a again %v, b %v; want one computer", ok, same, other)
	}
	first()
	if _, other := c.admit("b"); other {
		t.Fatal("the place was free while one of two offers was under way")
	}
	again()
	if _, other := c.admit("b"); !other {
		t.Fatal("the place was not given back")
	}
}
