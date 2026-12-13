package daemon

import (
	"context"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// TestHuntStopDuringTheFirstStart: `a2p2 stop` is honoured at any time
// (DESIGN 06d, "Networking and stopping"), and the between handler exists
// so that a stop is never lost between phases, start among them
// (daemon_run.go: "the local API refuses everything except stop, which
// must never be lost"). But a daemon that is still starting for the first
// time holds the home's lock while its socket — the only channel a stop
// travels on — does not exist yet: RunWith takes the lock, then makes the
// identity, opens the store and listens for the page, and only then makes
// the socket. A stop that lands there fails with "daemon not reachable"
// and the daemon runs on, so the next a2p2 command starts it again
// although the person stopped it.
//
// The start is held at its page listener, the last step before the
// socket, as a first start on a slow or loaded machine holds it.
func TestStopDuringTheFirstStart(t *testing.T) {
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "hunt", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	reached, release, ready := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	terminated := make(chan struct{}) // closed when the run ends, however
	var runErr error
	go func() {
		runErr = RunWith(context.Background(), home, "test", RunOpts{
			UIListen: func(addr string) (net.Listener, error) {
				close(reached)
				<-release // the first start is slow here, as it can be
				return net.Listen("tcp", addr)
			},
			Ready: func() { close(ready) },
		})
		close(terminated)
	}()
	// Whatever happens below, let the start go on and see the daemon off,
	// so a failure here leaves no daemon behind.
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		select {
		case <-terminated:
			return // it ended, e.g. stopped while it was starting
		case <-ready:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = Client(home).Call(ctx, "stop", nil, nil) // the socket exists by now
		case <-time.After(30 * time.Second):
			t.Error("the daemon neither started nor ended")
			return
		}
		select {
		case <-terminated:
		case <-time.After(30 * time.Second):
			t.Error("the daemon did not stop")
		}
	})
	select {
	case <-reached:
	case <-terminated:
		t.Fatalf("the daemon ended while starting: %v", runErr)
	case <-time.After(30 * time.Second):
		t.Fatal("the start did not reach its slow point")
	}
	// Here the daemon holds the home's lock and is still starting: its
	// socket does not exist yet. This is what `a2p2 stop` meets — its
	// status ping fails, the lock is held, so it sends a stop (main.go).
	if _, ok := Running(context.Background(), home); ok {
		t.Fatal("a daemon that is still starting answers status")
	}
	if WaitStopped(home, 0) {
		t.Fatal("the home's lock is free while a daemon starts")
	}
	// The stop must reach this daemon and end it, as it does while a
	// networking decision is applied and the socket is there.
	cl := Client(home)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Call(ctx, "stop", nil, nil); err != nil {
		t.Fatalf("a2p2 stop while the daemon is starting: %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-terminated:
		if runErr != nil {
			t.Fatalf("the daemon ended with %v after the stop", runErr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the daemon did not stop")
	}
	if !WaitStopped(home, 5*time.Second) {
		t.Fatal("the home's lock is still held after the stop")
	}
}
