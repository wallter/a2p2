package main

import (
	"errors"
	"os"
	"os/exec"
)

const replaces = false

// startAgain runs the new version in place of this one, which only passes its
// end on: Windows cannot replace a process.
func startAgain(path string, args []string) error {
	next := exec.Command(path, args[1:]...)
	next.Stdin, next.Stdout, next.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := next.Run()
	var ended *exec.ExitError
	if errors.As(err, &ended) {
		return childExit(ended.ExitCode())
	}
	return err
}
