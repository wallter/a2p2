//go:build linux || darwin

package localapi

import (
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

func openFiles() *OpenFiles {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil || lim.Cur == unix.RLIM_INFINITY {
		return nil
	}
	return countOpenFiles(lim.Cur, os.Open)
}

func countOpenFiles(limit uint64, open func(string) (*os.File, error)) *OpenFiles {
	dir := "/proc/self/fd"
	if runtime.GOOS == "darwin" {
		dir = "/dev/fd"
	}
	f, err := open(dir)
	if errors.Is(err, unix.EMFILE) {
		return &OpenFiles{Limit: limit, Exhausted: "process"}
	}
	if errors.Is(err, unix.ENFILE) {
		return &OpenFiles{Limit: limit, Exhausted: "system"}
	}
	if err != nil {
		return nil
	}
	defer f.Close()

	probe := strconv.FormatUint(uint64(f.Fd()), 10)
	usage := &OpenFiles{Limit: limit}
	for {
		names, err := f.Readdirnames(256)
		for _, name := range names {
			if name != probe {
				usage.Used++
			}
		}
		if err == io.EOF {
			return usage
		}
		if err != nil {
			return nil
		}
	}
}
