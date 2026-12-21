package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestStopDaemonBoundsWedgedSocketAndHonorsCancel(t *testing.T) {
	sock := filepath.Join(surfacetest.TempDir(t, "a2p2"), "wedged.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Accept connections and hold them open without replying to simulate a wedged daemon.
	accepted := make(chan net.Conn, 8)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	defer func() {
		ln.Close()
		for {
			select {
			case c := <-accepted:
				_ = c.Close()
			default:
				return
			}
		}
	}()

	origWait, origCall, origRetry, origCheck := stopWait, stopCallTimeout, stopRetry, waitStopped
	t.Cleanup(func() {
		stopWait, stopCallTimeout, stopRetry, waitStopped = origWait, origCall, origRetry, origCheck
	})
	stopWait = 250 * time.Millisecond
	stopCallTimeout = 80 * time.Millisecond
	stopRetry = 20 * time.Millisecond
	waitStopped = func(string, time.Duration) bool { return false }

	cl := localapi.NewClient(sock)
	defer cl.Close()

	start := time.Now()
	c := &cmd{ctx: context.Background(), home: t.TempDir()}
	if err := stopDaemon(c, cl); err == nil {
		t.Fatal("expected error from wedged socket")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("stopDaemon hung on wedged socket for %v", elapsed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	start = time.Now()
	c2 := &cmd{ctx: ctx, home: t.TempDir()}
	if err := stopDaemon(c2, cl); err == nil {
		t.Fatal("expected error on cancelled context")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("stopDaemon ignored context cancellation for %v", elapsed)
	}

	// Cancel after stop RPC succeeds while the daemon lock remains held.
	okSock := filepath.Join(surfacetest.TempDir(t, "a2p2"), "ok.sock")
	okLn, err := net.Listen("unix", okSock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})}
	go srv.Serve(okLn)
	t.Cleanup(func() { srv.Close(); okLn.Close() })
	okCl := localapi.NewClient(okSock)
	defer okCl.Close()

	stopWait = 5 * time.Second
	ctx3, cancel3 := context.WithCancel(context.Background())
	probed := false
	waitStopped = func(string, time.Duration) bool {
		probed = true
		cancel3()
		return false
	}
	start = time.Now()
	err = stopDaemon(&cmd{ctx: ctx3, home: t.TempDir()}, okCl)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled during lock wait, got %v", err)
	}
	if !probed {
		t.Fatal("waitStopped probe was never reached")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("stopDaemon ignored cancel during lock wait for %v", elapsed)
	}
}

func TestAskCapsOversizedLineAndDrainsToNewline(t *testing.T) {
	origStdin, origEnded := stdin, stdinEnded
	t.Cleanup(func() {
		stdin, stdinEnded = origStdin, origEnded
	})
	stdinEnded = false
	big := strings.Repeat("x", maxAskLineBytes+512) + "\nok\n"
	stdin = bufio.NewReader(strings.NewReader(big))

	if got := ask(""); got != "" {
		t.Fatalf("oversized ask() = %q, want empty string", got)
	}
	if stdinEnded {
		t.Fatal("oversized line followed by newline should not mark stdinEnded")
	}
	if got := ask(""); got != "ok" {
		t.Fatalf("next ask() after oversized line = %q, want %q", got, "ok")
	}
}
