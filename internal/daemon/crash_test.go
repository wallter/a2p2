package daemon

import (
	"os"
	"testing"
)

func TestOnlyTheSocketOfADeadDaemonIsRemovedByAStop(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if Crashed(home) {
		t.Fatal("a home without a socket")
	}
	if err := os.WriteFile(sockPath(home), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	running, err := openLock(home)
	if err != nil {
		t.Fatal(err)
	}
	if ForgetCrash(home) || !Crashed(home) {
		t.Fatal("took the socket of a daemon that runs")
	}
	releaseLock(running)
	if !ForgetCrash(home) || Crashed(home) {
		t.Fatal("the socket of a dead daemon stayed")
	}
}
