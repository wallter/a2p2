//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func isTerminal() bool { return isTerminalFile(os.Stdin) }

func isTerminalFile(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
