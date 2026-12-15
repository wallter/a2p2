package daemon

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// A stop that arrives while the run that applies a networking decision is
// still starting ends the daemon without an error: the stop is what ended
// that start. Listen holds the start so that the stop lands in it.
func TestAStopDuringANetworkingDecisionEndsTheDaemonWithoutError(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a daemon")
	}
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(home, Config{Name: "alpha", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = Client(home).Call(ctx, "stop", nil, nil) // in case the test failed before the stop
		os.RemoveAll(home)
	})

	// The peer listener of the run that applies the decision stalls here, so
	// the stop lands while that run is still starting.
	reached := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- RunWith(context.Background(), home, "test", RunOpts{
			Listen: func(string) (net.Listener, error) {
				once.Do(func() { close(reached) })
				<-release
				return net.Listen("tcp", "127.0.0.1:0")
			},
			Ready: func() { close(ready) },
		})
	}()

	select { // the first run, networking off, is up
	case <-ready:
	case err := <-done:
		t.Fatalf("the daemon did not start: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not start")
	}

	c := Client(home)
	var res localapi.NetResp // record a decision: networking on
	if err := c.Call(context.Background(), "net",
		localapi.NetReq{State: node.NetworkOn, Listen: "127.0.0.1:0"}, &res); err != nil {
		t.Fatalf("net on: %v", err)
	}

	select { // the new run has started and is applying the decision
	case <-reached:
	case err := <-done:
		t.Fatalf("the daemon ended before applying the decision: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the decision was not applied")
	}

	if err := c.Call(context.Background(), "stop", nil, nil); err != nil { // stop now
		t.Fatalf("stop: %v", err)
	}
	close(release) // the stalled run goes on against the daemon that is stopping

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a stop while a networking decision was being applied ended the daemon with %q", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the daemon did not stop")
	}
}

func TestWaitStoppedRequiresAnAccessibleLock(t *testing.T) {
	home := t.TempDir()
	if WaitStopped(filepath.Join(home, "missing"), 0) {
		t.Fatal("reported stopped without opening the lock")
	}
	if !WaitStopped(home, 0) {
		t.Fatal("unused home should have a free lock")
	}
}
