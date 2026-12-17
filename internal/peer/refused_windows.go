//go:build windows

package peer

import (
	"errors"
	"syscall"
)

const wsaeConnRefused = syscall.Errno(10061)

func isRefused(err error) bool {
	return errors.Is(err, wsaeConnRefused) || errors.Is(err, syscall.ECONNREFUSED)
}

const wsaeHostUnreach = syscall.Errno(10065)

func isNoRoute(err error) bool {
	return errors.Is(err, wsaeHostUnreach) || errors.Is(err, syscall.EHOSTUNREACH)
}
