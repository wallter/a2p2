//go:build unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// lock holds the bridge home's lock file: one bridge per home (3.6).
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another a2p2-bridge runs with this home")
	}
	return func() { f.Close() }, nil
}
