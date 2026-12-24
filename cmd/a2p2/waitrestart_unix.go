//go:build unix

package main

import (
	"os"
	"syscall"
)

// startAgain replaces this process, so that its parent goes on waiting for it.
// It returns only if that failed.
func startAgain(path string, args []string) error { return syscall.Exec(path, args, os.Environ()) }
