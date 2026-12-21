package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestStopWaitsForTheDaemonToExitAndSaysWhenItDidNot(t *testing.T) {
	d := newDaemonForCLI(t)
	oldWait, oldLimit, oldRetry := waitStopped, stopWait, stopRetry
	t.Cleanup(func() { waitStopped, stopWait, stopRetry = oldWait, oldLimit, oldRetry })
	stopWait = 300 * time.Millisecond
	stopRetry = 10 * time.Millisecond
	var gotHome string
	probes := 0
	waitStopped = func(home string, _ time.Duration) bool { gotHome = home; probes++; return true }
	if err := stopDaemon(newCmd(context.Background(), "stop"), d.cl); err != nil {
		t.Fatal(err)
	}
	if gotHome == "" || probes == 0 {
		t.Fatalf("stop did not wait for the daemon: home %q, probes %d", gotHome, probes)
	}
	waitStopped = func(string, time.Duration) bool { return false }
	if err := stopDaemon(newCmd(context.Background(), "stop"), d.cl); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("a daemon that did not exit in time: %v", err)
	}
}

func TestStopSaysTheNextCommandStartsItAgain(t *testing.T) {
	fresh := t.TempDir()
	t.Setenv("A2P2_HOME", fresh)
	out, serr, err := stopLine(t)
	if err != nil || out != "not running\n" || serr != "" {
		t.Fatalf("no daemon: out %q, stderr %q, err %v", out, serr, err)
	}
	d := wholeDaemon(t)
	t.Setenv("A2P2_HOME", d.home)
	out, serr, err = stopLine(t)
	if err != nil || out != "" || !strings.Contains(serr, "stopped; the next a2p2 command on this machine starts it again") {
		t.Fatalf("stop: out %q, stderr %q, err %v", out, serr, err)
	}
}

func stopLine(t *testing.T) (string, string, error) {
	t.Helper()
	ro, wo, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	re, we, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wo, we
	outc, errc := make(chan string), make(chan string)
	go func() { b, _ := io.ReadAll(ro); outc <- string(b) }()
	go func() { b, _ := io.ReadAll(re); errc <- string(b) }()
	err = run(context.Background(), "stop", nil)
	wo.Close()
	we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-outc, <-errc, err
}

func TestStopReachesADaemonWhoseSocketOpensAMomentLater(t *testing.T) {
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "sock")
	oldWait, oldRetry := waitStopped, stopRetry
	t.Cleanup(func() { waitStopped, stopRetry = oldWait, oldRetry })
	stopRetry = 20 * time.Millisecond
	stopped := make(chan struct{})
	waitStopped = func(_ string, _ time.Duration) bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Error(err)
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/stop") {
				close(stopped)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}\n"))
		})}
		t.Cleanup(func() { srv.Close() })
		_ = srv.Serve(ln)
	}()
	if err := stopDaemon(newCmd(context.Background(), "stop"), localapi.NewClient(sock)); err != nil {
		t.Fatalf("stop of a daemon still opening its socket: %v", err)
	}
}
