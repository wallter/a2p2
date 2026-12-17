package localapi

import (
	"os"
	"runtime"
)

func sockTemp() string {
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/tmp"
}
