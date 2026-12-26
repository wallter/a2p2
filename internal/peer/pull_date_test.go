package peer

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func TestOverTLSBothSidesOfAPullSeeTheOthersClock(t *testing.T) {
	t.Parallel()
	ahead := node.MachineOpts{Now: func() time.Time { return time.Now().Add(3*time.Hour + 5*time.Second) }}
	for _, asks := range []bool{true, false} {
		oa, ob := ahead, node.MachineOpts{}
		if asks {
			oa, ob = ob, oa
		}
		a, b := newPMOpts(t, "alice", true, oa), newPMOpts(t, "bob", false, ob)
		room := group(t, a, b)
		b.mustPull(room, a, node.PullOpts{})
		wrong, right := a, b
		if asks {
			wrong, right = b, a
		}
		if got := wrong.r.OwnClockText(); !strings.HasPrefix(got, "the clock of this computer is 3h ahead of the clock of ") {
			t.Errorf("the wrong clock asks %v: %q", asks, got)
		}
		// Both run on this computer, so what travels is its clock.
		if got := right.r.OwnClockText(); got != "" {
			t.Errorf("the right clock: %q", got)
		}
	}
}
