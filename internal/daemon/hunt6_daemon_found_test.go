package daemon

import (
	"context"
	"github.com/wallter/a2p2/internal/surfacetest"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

func TestStopDuringTheFirstStart(t *testing.T) {
	t.Parallel()
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "hunt", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	reached, release, ready := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	terminated := make(chan struct{})
	var runErr error
	go func() {
		runErr = RunWith(context.Background(), home, "test", RunOpts{
			UIListen: func(addr string) (net.Listener, error) {
				close(reached)
				<-release
				return net.Listen("tcp", addr)
			},
			Ready: func() { close(ready) },
		})
		close(terminated)
	}()

	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		select {
		case <-terminated:
			return
		case <-ready:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = Client(home).Call(ctx, "stop", nil, nil)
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

	if _, ok := Running(context.Background(), home); ok {
		t.Fatal("a daemon that is still starting answers status")
	}
	if WaitStopped(home, 0) {
		t.Fatal("the home's lock is free while a daemon starts")
	}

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
