//go:build windows

package harness

import "os"

func fileOwner(os.FileInfo) (int, bool) { return 0, false }
