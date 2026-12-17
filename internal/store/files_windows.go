//go:build windows

package store

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func syncDir(string) error { return nil }

var dirSyncDurable = false

const oNoFollow = 0

func fileIdent(f *os.File) (string, error) {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%x:%x:%x", d.VolumeSerialNumber, d.FileIndexHigh, d.FileIndexLow,
		uint64(d.LastWriteTime.HighDateTime)<<32|uint64(d.LastWriteTime.LowDateTime)), nil
}

const oNonBlock = 0

var getDriveType = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")

func driveRemote(root string) bool {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	const driveRemoteType = 4
	t, _, _ := getDriveType.Call(uintptr(unsafe.Pointer(p)))
	return t == driveRemoteType
}

func remoteOrDevice(path string) bool { return windowsRemoteOrDevice(path) }

func linkCount(f *os.File) int {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		return 0
	}
	return int(d.NumberOfLinks)
}

func linkTarget(t string) string {
	if rest, ok := strings.CutPrefix(t, `\??\`); ok && len(rest) >= 3 && rest[1] == ':' && rest[2] == '\\' {
		return rest
	}
	return t
}

var getFinalPathNameByHandle = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

func handlePath(f *os.File) (string, error) {
	buf := make([]uint16, 32768)
	n, _, err := getFinalPathNameByHandle.Call(f.Fd(), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n == 0 || n >= uintptr(len(buf)) {
		return "", err
	}
	p := syscall.UTF16ToString(buf[:n])
	if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(p, `\\?\`), nil
}
