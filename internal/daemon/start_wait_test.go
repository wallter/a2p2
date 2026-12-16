package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// Requirements: I5
func TestStartupWaitExtendsOnlyWhileTheDaemonAnswers(t *testing.T) {
	busy := &localapi.Error{Code: node.ErrorUnavailable, Retryable: true}
	for _, tc := range []struct {
		name         string
		first, later error
		after        time.Duration
		want         error
		elapsed      time.Duration
	}{
		{"slow database", busy, nil, 13 * time.Second, nil, 13 * time.Second},
		{"no socket", os.ErrNotExist, os.ErrNotExist, 0, errNoAnswer, 5 * time.Second},
		{"lost socket", busy, os.ErrNotExist, 8 * time.Second, errNoAnswer, 8 * time.Second},
		{"internal error", &localapi.Error{Code: node.ErrorInternal}, &localapi.Error{Code: node.ErrorInternal}, 0, errNoAnswer, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				probe := func(context.Context) error {
					if time.Since(start) < tc.after {
						return tc.first
					}
					return tc.later
				}
				err := answers(t.Context(), probe, nil)
				if !errors.Is(err, tc.want) {
					t.Fatalf("got %v, want %v", err, tc.want)
				}
				if elapsed := time.Since(start); elapsed != tc.elapsed {
					t.Fatalf("waited %s want %s", elapsed, tc.elapsed)
				}
			})
		})
	}
}

// Requirements: I5
func TestServiceAndFallbackShareOneStartupDeadline(t *testing.T) {
	home := t.TempDir()
	old := startDaemon
	defer func() { startDaemon = old }()
	for _, crash := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			started := false
			startDaemon = func(string) (<-chan error, error) {
				if !crash || started {
					t.Fatal("unexpected child")
				}
				started = true
				return nil, nil
			}
			start := time.Now()
			err := ensureReady(t.Context(), home, func(context.Context) error {
				if crash && !started && time.Since(start) >= 29*time.Second {
					return os.ErrNotExist
				}
				return &localapi.Error{Code: node.ErrorUnavailable}
			})
			if started != crash || time.Since(start) != 30*time.Second || !transitioning(err) || !localapi.RefusalOf(err).Retryable || !strings.Contains(err.Error(), logPath(home)) {
				t.Fatalf("crash %v, child %v, elapsed %s: %v", crash, started, time.Since(start), err)
			}
		})
	}
}

// Requirements: I5
func TestSlowStartupStillHonorsCancellationAndSchemaRefusal(t *testing.T) {
	for _, reason := range []error{store.ErrOldSchema, store.ErrNewSchema, context.Canceled} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			refused := make(chan error, 1)
			start := time.Now()
			time.AfterFunc(7*time.Second, func() {
				if reason == context.Canceled {
					cancel()
				} else {
					refused <- reason
				}
			})
			err := answers(ctx, func(context.Context) error { return &localapi.Error{Code: node.ErrorUnavailable} }, refused)
			if !errors.Is(err, reason) || time.Since(start) != 7*time.Second {
				t.Fatalf("got %v at %s, want %v at 7s", err, time.Since(start), reason)
			}
		})
	}
}

// Hold a real daemon between opening the socket and publishing the API.
// Requirements: I5
func TestConnectDoesNotSpawnWhileTheDaemonIsStarting(t *testing.T) {
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	if err := SaveConfig(home, Config{Name: "starting", UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reached, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- RunWith(ctx, home, "test", RunOpts{UIListen: func(addr string) (net.Listener, error) {
			close(reached)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return net.Listen("tcp", addr)
		}})
	}()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("daemon ended: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("daemon did not reach the page listener")
	}
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("daemon: %v", err)
		}
	}()
	old := startDaemon
	defer func() { startDaemon = old }()
	startDaemon = func(string) (<-chan error, error) { t.Fatal("second daemon started"); return nil, nil }
	if err := ping(ctx, Client(home), nil); !transitioning(err) {
		t.Fatalf("expected startup response: %v", err)
	}
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	ready := localapi.BriefStatus{Node: "previous"}
	if _, err := ConnectWithStatus(short, home, &ready); !errors.Is(err, context.DeadlineExceeded) || ready.Node != "" {
		t.Fatalf("short caller: %v, ready %+v", err, ready)
	}
	close(release)
	c, err := ConnectWithStatus(ctx, home, &ready)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.BriefStatus(ctx)
	if err != nil || ready.Local == "" || ready.Node == "" || ready.Local != st.Local || ready.Node != st.Node {
		t.Fatalf("readiness IDs %+v, current %+v, err %v", ready, st, err)
	}
}
