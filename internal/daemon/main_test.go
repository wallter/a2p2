package daemon

import (
	"os"
	"os/user"
	"testing"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestMain(m *testing.M) { os.Exit(surfacetest.InOwnHome(m.Run)) }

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
