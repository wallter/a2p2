package daemon

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const (
	logMax   = 10 << 20
	logEvery = 10 * time.Second
)

func logPath(home string) string { return filepath.Join(home, "daemon.log") }

func rotateLog(path string, max int64) error {
	fi, err := os.Stat(path)
	if err != nil || fi.Size() <= max || !fi.Mode().IsRegular() {
		if os.IsNotExist(err) {
			err = nil
		}
		return err
	}
	err = archiveLog(path, fi.Size(), max)
	if terr := os.Truncate(path, 0); terr != nil {
		return terr
	}
	return err
}

func archiveLog(path string, size, max int64) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	if _, err := src.Seek(size-max, io.SeekStart); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, io.LimitReader(src, max))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path+".1")
}

func keepLog(ctx context.Context, path string, max int64, every time.Duration) {
	if every <= 0 {
		every = logEvery
	}
	warned := false
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := rotateLog(path, max); err != nil && !warned {
			warned = true
			slog.Warn("the daemon log could not be rotated", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
