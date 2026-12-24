//go:build unix

package main

import (
	"os"
	"syscall"
)

// replaces says that startAgain keeps the process, so an MCP server can use it too.
const replaces = true

// startAgain replaces this process, so that its parent goes on waiting for it.
// It returns only if that failed.
func startAgain(path string, args []string) error { return syscall.Exec(path, args, os.Environ()) }
