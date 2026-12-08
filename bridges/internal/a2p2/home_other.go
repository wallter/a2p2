//go:build !unix

package a2p2

import (
	"fmt"
	"os"
)

// CheckHome on Windows checks only that the home is a directory: the home's
// access control list protects the socket, and the client presents the
// local key the daemon writes there (Client.Call). The daemon's own check
// of the access control list is not repeated here yet.
func CheckHome(home string) (string, error) {
	fi, err := os.Lstat(home)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory (symlinks are not followed)", home)
	}
	return home, nil
}

// CheckPrivateDir is CheckHome for the bridge's own home (B5).
func CheckPrivateDir(dir string) error { _, err := CheckHome(dir); return err }
