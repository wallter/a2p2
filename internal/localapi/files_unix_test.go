//go:build !windows

package localapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

func TestDevicePathsUnreadableFilesAndLinkLoopsAreRefusedWithTheirOwnReason(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	m := newFilesMachine(t)
	secret := writeFile(t, "secret.txt", "hidden")
	if err := os.Chmod(secret, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secret, 0o600) })
	for _, p := range []string{
		"/dev/null",
		"/proc/self/cmdline",
		"/sys/kernel/vmcoreinfo",
	} {
		err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{p}}, nil)
		var e *Error
		if !errors.As(err, &e) || e.Code != node.ErrorInvalid ||
			!strings.Contains(e.Msg, "it is a device or system path") || !strings.Contains(e.Msg, p) {
			t.Errorf("%s: %v", p, err)
		}
	}
	err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{secret}}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != node.ErrorInvalid ||
		!strings.Contains(e.Msg, "no permission to read it") || !strings.Contains(e.Msg, secret) {
		t.Errorf("unreadable: %v", err)
	}

	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	err = m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{loop}}, nil)
	if !errors.As(err, &e) || e.Code != node.ErrorInvalid ||
		!strings.Contains(e.Msg, "it has too many symbolic links") || !strings.Contains(e.Msg, loop) {
		t.Errorf("link loop: %v", err)
	}
}

func TestAnOrdinaryFileInMemoryUnderDevShmGoesLikeAnyOther(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("/dev/shm", "a2p2-test-")
	if err != nil {
		t.Skipf("cannot write /dev/shm: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	m := newFilesMachine(t)
	p := filepath.Join(dir, "x.txt")
	if err := os.WriteFile(p, []byte("in memory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{p}}, nil); err != nil {
		t.Fatalf("a regular file under /dev/shm: %v", err)
	}

	err = m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{dir}}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != node.ErrorInvalid || !strings.Contains(e.Msg, "it is not a regular file") {
		t.Errorf("a directory under /dev/shm: %v", err)
	}
}
