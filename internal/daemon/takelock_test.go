package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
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
	case <-time.After(2 * lockRest):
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

// While a service's daemon waits, a client that finds no daemon leaves the
// start to it; once the service is gone, clients start one again.
func TestAClientLeavesTheStartToAWaitingService(t *testing.T) {
	m := newMachine(t, "lock")
	started := 0
	old := startDaemon
	startDaemon = func(string) (<-chan error, error) { started++; return nil, errors.New("a client started a daemon") }
	t.Cleanup(func() { startDaemon = old })
	if serviceStands(m.home) {
		t.Fatal("a daemon without --wait counts as a service")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunWith(ctx, m.home, "test", RunOpts{WaitLock: true}) }()
	for !serviceStands(m.home) {
		time.Sleep(lockPoll / 10)
	}
	m.stop()
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	if _, err := Connect(gone, m.home); err == nil || started != 0 {
		t.Fatalf("a caller that gave up: %v, %d daemons started", err, started)
	}
	if _, err := Connect(context.Background(), m.home); err != nil || started != 0 {
		t.Fatalf("connect while the service takes over: %v, %d daemons started", err, started)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("ended with %v", err)
	}
	if _, err := Connect(context.Background(), m.home); err == nil || started != 1 {
		t.Fatalf("connect with no service: %v, %d daemons started", err, started)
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

// A home restored while the service's daemon waits has a new lock file: the
// one that counts is the one at the path, not the one seen first.
func TestWaitingDaemonFollowsAReplacedLockFile(t *testing.T) {
	home := t.TempDir()
	old, err := openLock(home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan error, 1)
	go func() {
		f, err := takeLock(ctx, home, true)
		if err == nil {
			f.Close()
		}
		got <- err
	}()
	time.Sleep(2 * lockPoll) // it has most likely seen the old file by now
	path := filepath.Join(home, "lock")
	if err := os.Rename(path, path+".old"); err != nil {
		t.Skip("an open file cannot be renamed here:", err)
	}
	held, err := openLock(home)
	if err != nil {
		t.Skip("the waiting daemon had the new file first:", err)
	}
	old.Close()
	select {
	case err := <-got:
		t.Fatalf("took the old file's lock while the new one is held: %v", err)
	case <-time.After(2*lockRest + lockPoll):
	}
	held.Close()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

// Only a lock another daemon holds is waited for; any other failure ends
// the start with its reason.
func TestWaitingDaemonReportsALockThatCannotBeTaken(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(context.Background(), home, true); err == nil || errors.Is(err, errWaitEnded) {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitingDaemonToldToEndTakesNoFreeLock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := takeLock(ctx, t.TempDir(), true); !errors.Is(err, errWaitEnded) {
		t.Fatalf("err = %v", err)
	}
}

// A refused schema cannot become ready by retrying the same socket.
func TestConnectReportsUnsupportedSchemaFromChild(t *testing.T) {
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	old := startDaemon
	t.Cleanup(func() { startDaemon = old })
	for _, reason := range []error{store.ErrOldSchema, store.ErrNewSchema} {
		startDaemon = func(string) (<-chan error, error) {
			refused := make(chan error, 1)
			refused <- reason
			return refused, nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err := Connect(ctx, home)
		cancel()
		if !errors.Is(err, reason) {
			t.Fatalf("connect: %v", err)
		}
	}
}
