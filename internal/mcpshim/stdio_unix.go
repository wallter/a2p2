//go:build unix

package mcpshim

import (
	"errors"
	"io"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

func stdinReady() error {
	for {
		_, err := unix.Poll([]unix.PollFd{{Fd: int32(unix.Stdin), Events: unix.POLLIN}}, -1)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func readStdin(p []byte) (int, error) {
	n, err := unix.Read(unix.Stdin, p)
	switch {
	case errors.Is(err, unix.EINTR), errors.Is(err, unix.EAGAIN):
		return 0, nil
	case err != nil:
		return 0, err
	case n == 0:
		return 0, io.EOF
	}
	return n, nil
}

// inherit gives b to the program that replaces this one, in an open file
// without a name: neither the environment nor another user can show it.
func inherit(home string, b []byte) (fd string, done func(), err error) {
	f, err := os.CreateTemp(home, ".mcp-*")
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	if err := os.Remove(f.Name()); err != nil {
		return "", nil, err
	}
	if _, err := f.Write(b); err != nil {
		return "", nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", nil, err
	}
	n, err := unix.Dup(int(f.Fd())) // the copy stays open through exec
	if err != nil {
		return "", nil, err
	}
	return strconv.Itoa(n), func() { _ = unix.Close(n) }, nil
}
