//go:build !windows

package localapi

// D107: the reasons the path rules refuse that only Unix has: no
// permission to read a file, a device or system path, too many symbolic
// links, and the one exception — an ordinary file in memory under
// /dev/shm goes like any other.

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
	// a loop of symbolic links is refused for its own reason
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

// TestAnOrdinaryFileInMemoryUnderDevShmGoesLikeAnyOther (D107): the one
// exception to the device-path rule. Everything else under /dev, /proc and
// /sys stays refused (the test above), and so does anything under
// /dev/shm that is not a regular file.
func TestAnOrdinaryFileInMemoryUnderDevShmGoesLikeAnyOther(t *testing.T) {
	if _, err := os.Stat("/dev/shm"); err != nil {
		t.Skip("no /dev/shm on this system")
	}
	m := newFilesMachine(t)
	p := filepath.Join("/dev/shm", "a2p2-test-"+t.Name())
	if err := os.WriteFile(p, []byte("in memory"), 0o600); err != nil {
		t.Skipf("cannot write /dev/shm: %v", err)
	}
	t.Cleanup(func() { os.Remove(p) })
	if err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{p}}, nil); err != nil {
		t.Fatalf("a regular file under /dev/shm: %v", err)
	}
	// a directory there is not a regular file, like anywhere else
	d := p + ".d"
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Skipf("cannot make a directory under /dev/shm: %v", err)
	}
	t.Cleanup(func() { os.Remove(d) })
	err := m.c.Call(context.Background(), "send", SendReq{Agent: m.alice, Room: "team", Text: "x", Files: []string{d}}, nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != node.ErrorInvalid || !strings.Contains(e.Msg, "it is not a regular file") {
		t.Errorf("a directory under /dev/shm: %v", err)
	}
}
