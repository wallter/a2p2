//go:build windows

package store

import (
	"errors"
	"fmt"
	"io/fs"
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

func openLeafNoFollow(root *os.Root, name string, flags int, perm fs.FileMode) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, ErrBadPath
	}
	lst, lerr := root.Lstat(name)
	if lerr == nil {
		if lst.Mode()&fs.ModeSymlink != 0 || !lst.Mode().IsRegular() {
			return nil, ErrNotRegular
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return nil, lerr
	}
	f, err := root.OpenFile(name, flags, perm)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || (lerr == nil && !os.SameFile(st, lst)) {
		f.Close()
		return nil, ErrNotRegular
	}
	return f, nil
}
