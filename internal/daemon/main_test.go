package daemon

import (
	"fmt"
	"os"
	"os/user"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2h")
	if err == nil {
		err = surfacetest.OwnHome(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

func TestADaemonOfATestFindsNoProgramOfThePerson(t *testing.T) {
	t.Parallel()
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	if home, err := os.UserHomeDir(); err != nil || home == me.HomeDir {
		t.Fatalf("the tests of this package use the home of the person: %s %v", home, err)
	}
}
