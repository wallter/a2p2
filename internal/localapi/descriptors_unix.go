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

// Sample the daemon itself. Its supervisor can set a different limit
// from the one inherited by the terminal running doctor.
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
	// Count in batches, without reading paths or counting the probe itself.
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
