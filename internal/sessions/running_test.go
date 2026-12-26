package sessions

import (
	"os"
	"os/exec"
	"testing"
)

func TestAProcessRunsUntilItEnds(t *testing.T) {
	t.Parallel()
	if !Running(os.Getpid()) {
		t.Error("the test's own process does not count as running")
	}
	ended := exec.Command(os.Args[0], "-test.run=^$")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	if Running(ended.Process.Pid) || Running(0) {
		t.Error("a process that is not there counts as running")
	}
}
