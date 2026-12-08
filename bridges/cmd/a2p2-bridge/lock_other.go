//go:build !unix

package main

import (
	"errors"
	"os"
)

// lock holds the bridge home's lock file: one bridge per home (3.6). Without
// flock, the file is created exclusively and removed at exit; one left by a
// crash is removed by hand.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errors.New("another a2p2-bridge runs with this home, or one crashed: remove " + path)
	}
	return func() { f.Close(); os.Remove(path) }, nil
}
