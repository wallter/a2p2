//go:build !windows

package peer

import (
	"errors"
	"syscall"
)

func isRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

func isNoRoute(err error) bool { return errors.Is(err, syscall.EHOSTUNREACH) }
