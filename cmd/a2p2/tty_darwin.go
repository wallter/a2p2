package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const ioctlGetTermios = syscall.TIOCGETA

// flushInput drops what the terminal holds that nothing has read yet.
func flushInput(f *os.File) {
	_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCFLUSH, syscall.O_RDONLY+1) // FREAD
}
