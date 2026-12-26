package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const ioctlGetTermios = syscall.TCGETS

// flushInput drops what the terminal holds that nothing has read yet.
func flushInput(f *os.File) { _ = unix.IoctlSetInt(int(f.Fd()), unix.TCFLSH, unix.TCIFLUSH) }
