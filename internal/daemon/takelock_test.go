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
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestWaitingDaemonTakesOverWhenTheOtherEnds(t *testing.T) {
	t.Parallel()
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

func TestWaitingDaemonEndsCleanlyWhenToldTo(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	m := newMachine(t, "lock")
	err := RunWith(context.Background(), m.home, "test", RunOpts{})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitingDaemonFollowsAReplacedLockFile(t *testing.T) {
	t.Parallel()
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
	time.Sleep(2 * lockPoll)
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

func TestWaitingDaemonReportsALockThatCannotBeTaken(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(context.Background(), home, true); err == nil || errors.Is(err, errWaitEnded) {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitingDaemonToldToEndTakesNoFreeLock(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := takeLock(ctx, t.TempDir(), true); !errors.Is(err, errWaitEnded) {
		t.Fatalf("err = %v", err)
	}
}

func TestConnectReportsUnsupportedSchemaFromChild(t *testing.T) {
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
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
