package daemon

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestTheDaemonLogIsRotatedBySizeAndOneOldFileKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	w, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	const max = 1000
	write := func(s string) {
		if _, err := w.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write("z" + strings.Repeat("a", max))
	if err := rotateLog(path, max); err != nil {
		t.Fatal(err)
	}
	if read(path) != "" || read(path+".1") != strings.Repeat("a", max) {
		t.Fatal("first rotation")
	}
	write("next line\n")
	if read(path) != "next line\n" {
		t.Fatalf("the daemon's handle does not write at the start of the emptied log: %q", read(path))
	}
	write(strings.Repeat("b", max))
	if err := rotateLog(path, max); err != nil {
		t.Fatal(err)
	}
	if read(path) != "" || read(path+".1") != strings.Repeat("b", max) {
		t.Fatal("second rotation")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Fatalf("files kept: %v", ents)
	}

	if fi, _ := os.Stat(path + ".1"); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("daemon.log.1 mode %o", fi.Mode().Perm())
	}
}

func TestADaemonLogWithinItsSizeIsLeftAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.log")
	if err := rotateLog(path, 10); err != nil {
		t.Fatalf("no log: %v", err)
	}
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rotateLog(path, 10); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "0123456789" {
		t.Fatalf("log changed: %q", b)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("daemon.log.1 made: %v", err)
	}
}

func TestKeepLogRotatesWhileRunning(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "daemon.log")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { keepLog(ctx, path, 10, 10*time.Millisecond); close(done) }()
	time.Sleep(30 * time.Millisecond)
	if err := os.WriteFile(path, []byte(strings.Repeat("z", 11)), 0o600); err != nil {
		t.Fatal(err)
	}
	surfacetest.Eventually(t, 60*time.Second, "a rotation", func() bool { _, err := os.Stat(path + ".1"); return err == nil })
	cancel()
	<-done
}

func TestDaemonShutdownWaitsForKeepLogBeforeReleasingLock(t *testing.T) {
	t.Parallel()
	home := surfacetest.TempDir(t, "a2p2")
	if err := SaveConfig(home, Config{UI: "127.0.0.1:0"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	logDone := make(chan struct{})
	release := make(chan struct{})
	var exited atomic.Bool
	runDone := make(chan error, 1)

	go func() {
		runDone <- RunWith(ctx, home, "test", RunOpts{
			Ready: func() { close(ready) },
			keepLog: func(kctx context.Context, path string, max int64, _ time.Duration) {
				keepLog(kctx, path, max, 10*time.Millisecond)
				close(logDone)
				<-release
				exited.Store(true)
			},
		})
	}()

	select {
	case <-ready:
	case err := <-runDone:
		t.Fatalf("daemon exited before ready: %v", err)
	case <-time.After(15 * time.Second):
		cancel()
		close(release)
		t.Fatal("daemon did not become ready")
	}

	cancel()
	select {
	case <-logDone:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("keepLog did not observe shutdown cancellation")
	}

	select {
	case err := <-runDone:
		close(release)
		t.Fatalf("RunWith returned before keepLog exited: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	if lk, err := takeLock(context.Background(), home, false); err == nil {
		lk.Close()
		close(release)
		t.Fatal("daemon lock was released before keepLog exited")
	}

	close(release)
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("RunWith returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunWith did not return after keepLog exited")
	}
	if !exited.Load() {
		t.Fatal("keepLog had not exited when RunWith returned")
	}
	lk, err := takeLock(context.Background(), home, false)
	if err != nil {
		t.Fatalf("daemon lock was not released after shutdown: %v", err)
	}
	lk.Close()
}

func TestALogThatCannotBeArchivedIsStillEmptied(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		block func(t *testing.T, dir, path string)
	}{
		{"daemon.log.1 cannot be replaced", func(t *testing.T, dir, path string) {
			if err := os.MkdirAll(filepath.Join(path+".1", "x"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"no file can be made beside the log", func(t *testing.T, dir, path string) {
			if runtime.GOOS == "windows" {
				t.Skip("Go's Chmod sets only the read-only attribute on Windows, which does not stop new files in a directory; the other case runs there")
			}
			if os.Getuid() == 0 {
				t.Skip("root may create files in any directory")
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "daemon.log")
			if err := os.WriteFile(path, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
				t.Fatal(err)
			}
			c.block(t, dir, path)
			if err := rotateLog(path, 10); err == nil {
				t.Fatal("no error for a log that could not be archived")
			}
			if fi, err := os.Stat(path); err != nil || fi.Size() != 0 {
				t.Fatalf("the log was not emptied: %v %v", fi, err)
			}
			if fi, err := os.Stat(path + ".1"); err == nil && fi.Mode().IsRegular() {
				t.Fatal("daemon.log.1 was made")
			}
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				if strings.HasSuffix(e.Name(), ".tmp") {
					t.Fatalf("a temporary file was left: %s", e.Name())
				}
			}
		})
	}
}
