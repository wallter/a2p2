//go:build unix

package daemon

import (
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestListenLocalSetsOwnerReadWriteWithoutChangingUmask(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	var wg sync.WaitGroup
	errs := make(chan error, 64)
	start := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 8 {
				sub, err := os.MkdirTemp(dir, "n")
				if err != nil {
					errs <- err
					return
				}
				di, err := os.Lstat(sub)
				if err != nil {
					errs <- err
					return
				}
				if di.Mode().Perm()&0o100 == 0 {
					t.Errorf("directory mode = %#o, missing owner execute bit", di.Mode().Perm())
				}
				sock := filepath.Join(sub, "sock")
				ln, err := listenLocal(sock)
				if err != nil {
					errs <- err
					return
				}
				fi, err := os.Lstat(sock)
				ln.Close()
				if err != nil {
					errs <- err
					return
				}
				if perm := fi.Mode().Perm(); perm != 0o600 {
					t.Errorf("socket mode = %#o, want 0600", perm)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestSockPathRelativeLeadingAtUsesFilesystemSocket(t *testing.T) {
	base, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2at")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	t.Chdir(base)

	if err := os.Mkdir("@work", 0o700); err != nil {
		t.Fatal(err)
	}
	sock := sockPath("@work")
	ln, err := listenLocal(sock)
	if err != nil {
		t.Fatalf("listenLocal(%q): %v", sock, err)
	}
	defer ln.Close()

	fi, err := os.Lstat(sock)
	if err != nil {
		t.Fatalf("lstat(%q): %v", sock, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket mode = %#o, want 0600", perm)
	}
	accepted := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Close()
		}
		accepted <- err
	}()
	c, err := net.Dial("unix", sockPath("@work"))
	if err != nil {
		t.Fatalf("dial(%q): %v", sock, err)
	}
	c.Close()
	if err := <-accepted; err != nil {
		t.Fatalf("accept: %v", err)
	}
}
