package daemon

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A service whose daemon finds another one running (a client started it
// while the service was down) takes over when that one ends, instead of
// failing again and again.
func TestWaitingDaemonTakesOverWhenTheOtherEnds(t *testing.T) {
	m := newMachine(t, "lock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- RunWith(ctx, m.home, "test", RunOpts{WaitLock: true, Ready: func() { close(ready) }})
	}()
	select {
	case err := <-done:
		t.Fatalf("the waiting daemon ended while the other ran: %v", err)
	case <-ready:
		t.Fatal("two daemons run for one home")
	case <-time.After(2 * lockLook):
	}
	m.stop()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the waiting daemon ended instead of taking over: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("the waiting daemon did not take over")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ended with %v", err)
	}
}

// Stopping the service while its daemon waits is no failure.
func TestWaitingDaemonEndsCleanlyWhenToldTo(t *testing.T) {
	m := newMachine(t, "lock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunWith(ctx, m.home, "test", RunOpts{WaitLock: true}) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the waiting daemon did not end")
	}
}

func TestSecondDaemonIsRefusedWithoutWait(t *testing.T) {
	m := newMachine(t, "lock")
	err := RunWith(context.Background(), m.home, "test", RunOpts{})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("err = %v", err)
	}
}
