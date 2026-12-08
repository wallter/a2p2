//go:build unix

package config

import (
	"fmt"
	"os"
	"syscall"
)

func ownedByMe(fi os.FileInfo, path string) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is owned by another user", path)
	}
	return nil
}
