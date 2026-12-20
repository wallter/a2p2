//go:build windows

package store

import "testing"

func TestRemoteAndDevicePathsAreRefusedByNameBeforeAnyIO(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		`\\server\share\a.txt`: true, `\\?\C:\a.txt`: true, `\\.\PhysicalDrive0`: true, `//server/share/a.txt`: true,
		`C:\tmp\NUL`: true, `C:\tmp\con.txt`: true, `C:\tmp\COM1 .log`: true,
		`\??\UNC\evil.example\s\a.txt`: true, `C:\tmp\a.txt:s`: true, `C:\tmp\NUL:`: true, `C:\tmp\COM0`: true,
		`C:\tmp\a.txt`: false, `C:\tmp\console.txt`: false,
	} {
		if got := RemoteOrDevice(p); got != want {
			t.Errorf("RemoteOrDevice(%q) = %v, want %v", p, got, want)
		}
	}
}
