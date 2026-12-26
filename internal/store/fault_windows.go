package store

import (
	"errors"

	"golang.org/x/sys/windows"
)

func diskFault(err error) string {
	switch {
	case errors.Is(err, windows.ERROR_DISK_FULL), errors.Is(err, windows.ERROR_HANDLE_DISK_FULL), errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED):
		return FaultFull
	case errors.Is(err, windows.ERROR_WRITE_PROTECT):
		return FaultReadOnly
	}
	return ""
}
